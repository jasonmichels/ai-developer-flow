package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8747", ":8747", "example.com:8747", "192.168.1.1:8747"} {
		if loopback(addr) == nil {
			t.Fatal("public binding allowed", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8747", "[::1]:8747"} {
		if err := loopback(addr); err != nil {
			t.Fatal(err)
		}
	}
}
func TestAuthTokenStableAndPrivate(t *testing.T) {
	dir := t.TempDir()
	a, err := authToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := authToken(dir)
	if err != nil || a != b || len(a) < 32 {
		t.Fatal("invalid token persistence")
	}
	p := filepath.Join(dir, "auth-token")
	if err = os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = authToken(dir); err == nil {
		t.Fatal("world-readable token accepted")
	}
}
