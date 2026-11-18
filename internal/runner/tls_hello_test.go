package runner

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func helloFixture(host string, extraKind uint16) []byte {
	name := []byte(host)
	sni := []byte{0, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(sni, uint16(len(name)+3))
	binary.BigEndian.PutUint16(sni[3:], uint16(len(name)))
	sni = append(sni, name...)
	ext := []byte{0, 0, 0, 0}
	binary.BigEndian.PutUint16(ext[2:], uint16(len(sni)))
	ext = append(ext, sni...)
	if extraKind != 0 {
		ext = append(ext, byte(extraKind>>8), byte(extraKind), 0, 0)
	}
	body := make([]byte, 34)
	body[0] = 3
	body[1] = 3
	body = append(body, 0, 0, 2, 0x13, 1, 1, 0, byte(len(ext)>>8), byte(len(ext)))
	body = append(body, ext...)
	hello := []byte{1, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	hello = append(hello, body...)
	record := []byte{22, 3, 1, byte(len(hello) >> 8), byte(len(hello))}
	return append(record, hello...)
}
func TestClientHelloValidatesServerNameAndRejectsECH(t *testing.T) {
	for _, tc := range []struct {
		host string
		ext  uint16
		ok   bool
	}{{"chatgpt.com", 0, true}, {"api.openai.com", 0, true}, {"chatgpt.com", 0xfe0d, false}, {"chatgpt.com", 0xffce, false}, {"chatgpt.com", 0x1234, false}, {"", 0, false}} {
		wire := helloFixture(tc.host, tc.ext)
		_, host, err := readClientHello(bytes.NewReader(wire))
		if (err == nil) != tc.ok {
			t.Fatalf("%s ext %x: %v", tc.host, tc.ext, err)
		}
		if err == nil && host != tc.host {
			t.Fatal(host)
		}
	}
	bad := helloFixture("chatgpt.com", 0)
	bad[0] = 23
	if _, _, err := readClientHello(bytes.NewReader(bad)); err == nil {
		t.Fatal("non-handshake accepted")
	}
	bad = helloFixture("chatgpt.com", 0)
	bad = bad[:len(bad)-2]
	if _, _, err := readClientHello(bytes.NewReader(bad)); err == nil {
		t.Fatal("truncated handshake accepted")
	}
}
func TestCurrentTLSClientHelloIsSupported(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = server.SetReadDeadline(time.Now().Add(time.Second))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = tls.Client(client, &tls.Config{ServerName: "chatgpt.com", MinVersion: tls.VersionTLS12}).Handshake()
	}()
	_, host, err := readClientHello(server)
	_ = server.Close()
	<-done
	if err != nil || host != "chatgpt.com" {
		t.Fatalf("Go TLS handshake rejected: %s %v", host, err)
	}
}

func TestProxyRejectsDifferentTLSHostname(t *testing.T) {
	p, err := startProviderProxy("codex")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	conn, err := net.DialTimeout("tcp", p.address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = conn.Write([]byte("CONNECT chatgpt.com:443 HTTP/1.1\r\nHost: chatgpt.com:443\r\n\r\n"))
	response := make([]byte, len("HTTP/1.1 200 Connection Established\r\n\r\n"))
	if _, err = io.ReadFull(conn, response); err != nil {
		t.Fatal(err)
	}
	// This must be rejected before dialing any upstream host.
	_, _ = conn.Write(helloFixture("example.com", 0))
	one := make([]byte, 1)
	if n, err := conn.Read(one); n != 0 || err == nil {
		t.Fatal("mismatched SNI tunnel was not closed")
	}
}
