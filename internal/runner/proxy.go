package runner

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// providerProxy is an ephemeral CONNECT-only tunnel. Seatbelt permits the
// child to connect only here, and this server permits only its provider's TLS
// endpoints. No request bodies, headers, tokens, or TLS contents are logged.
type providerProxy struct {
	address     string
	server      *http.Server
	listener    net.Listener
	allowed     map[string]bool
	mu          sync.Mutex
	connections map[net.Conn]bool
	closed      bool
}

func startProviderProxy(provider string) (*providerProxy, error) {
	hosts := []string{"api.openai.com", "chatgpt.com", "auth.openai.com"}
	if provider == "claude" {
		hosts = []string{"api.anthropic.com", "claude.ai", "platform.claude.com", "console.anthropic.com"}
	} else if provider != "codex" {
		return nil, errors.New("unsupported provider proxy")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &providerProxy{address: l.Addr().String(), listener: l, allowed: map[string]bool{}, connections: map[net.Conn]bool{}}
	for _, h := range hosts {
		p.allowed[h] = true
	}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() { _ = p.server.Serve(l) }()
	return p, nil
}
func (p *providerProxy) environment() []string {
	url := "http://" + p.address
	return []string{"HTTPS_PROXY=" + url, "HTTP_PROXY=" + url, "ALL_PROXY=" + url, "https_proxy=" + url, "http_proxy=" + url, "all_proxy=" + url, "NO_PROXY=", "no_proxy="}
}
func (p *providerProxy) Close() {
	_ = p.server.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for c := range p.connections {
		_ = c.Close()
	}
}
func (p *providerProxy) track(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = c.Close()
		return false
	}
	p.connections[c] = true
	return true
}
func (p *providerProxy) untrack(c net.Conn) {
	p.mu.Lock()
	delete(p.connections, c)
	p.mu.Unlock()
	_ = c.Close()
}
func (p *providerProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
		return
	}
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || port != "443" || !p.allowed[strings.ToLower(host)] || strings.ContainsAny(host, "/@\\") {
		http.Error(w, "provider destination denied", http.StatusForbidden)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "tunneling unavailable", http.StatusInternalServerError)
		return
	}
	client, buffer, err := hijacker.Hijack()
	if err != nil {
		return
	}
	if !p.track(client) {
		return
	}
	defer p.untrack(client)
	if _, err = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err = buffer.Flush(); err != nil {
		return
	}
	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	hello, sni, err := readClientHello(buffer)
	if err != nil || sni != strings.ToLower(host) {
		return
	}
	_ = client.SetReadDeadline(time.Time{})
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return
	}
	var target net.Conn
	for _, address := range addresses {
		ip := address.IP
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
			continue
		}
		target, err = (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if err == nil {
			break
		}
	}
	if target == nil {
		return
	}
	if !p.track(target) {
		return
	}
	defer p.untrack(target)
	if _, err = target.Write(hello); err != nil {
		return
	}
	done := make(chan struct{}, 1)
	go func() {
		_, _ = io.Copy(target, buffer)
		if tcp, ok := target.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		done <- struct{}{}
	}()
	_, _ = io.Copy(client, target)
	_ = client.Close()
	_ = target.Close()
	<-done
}
