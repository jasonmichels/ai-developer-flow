package runner

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestLinuxProxyBridgeUsesPrivateProviderEndpoint(t *testing.T) {
	p, err := startSandboxProxy("claude")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	endpoints := p.sandboxAddresses()
	if len(endpoints) != 2 || endpoints[0] != guestProxyAddress || p.listener.Addr().Network() != "unix" {
		t.Fatalf("unexpected sandbox endpoints: %v", endpoints)
	}
	info, err := os.Stat(p.socketDir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("host proxy directory must be owner-only", err)
	}
	// Model the listener in the child namespace on a unique local port so the
	// transport/allowlist test can also run without unprivileged namespaces.
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go serveGuestProxy(listener, endpoints[1])
	connect := func(host string) (*net.TCPConn, *bufio.Reader, *http.Response) {
		t.Helper()
		c, err := net.DialTCP("tcp4", nil, listener.Addr().(*net.TCPAddr))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, err = fmt.Fprintf(c, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", host, host)
		if err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(c)
		response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
		if err != nil {
			t.Fatal(err)
		}
		return c, reader, response
	}
	c, _, res := connect("example.com")
	_ = c.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("non-provider request returned %s", res.Status)
	}
	c, reader, res := connect("api.anthropic.com")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("provider CONNECT returned %s", res.Status)
	}
	if _, err = c.Write(helloFixture("example.com", 0)); err != nil {
		t.Fatal(err)
	}
	if _, err = reader.ReadByte(); err != io.EOF {
		t.Fatalf("mismatched ClientHello should close the tunnel: %v", err)
	}
	p.Close()
	if _, err := os.Stat(p.socketDir); !os.IsNotExist(err) {
		t.Fatalf("lingering host proxy directory: %v", err)
	}
}
