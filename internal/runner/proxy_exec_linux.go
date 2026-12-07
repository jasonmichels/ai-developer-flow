package runner

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const (
	guestBridgeExecutable = "/run/developeragent/engineer"
	guestProxySocket      = "/run/developeragent/proxy.sock"
)

// RunSandboxProxyExec is the child entry point inside the Linux namespaces.
// The network namespace has only loopback. The only host socket mounted in the
// sandbox serves the existing CONNECT and ClientHello validation directly.
func RunSandboxProxyExec(args []string) (int, error) {
	if len(args) == 0 || (args[0] != guestClaude && args[0] != guestCodex) {
		return 1, errors.New("expected a sandbox provider executable")
	}
	if err := restrictLinuxReviewSockets(); err != nil {
		return 1, err
	}
	listener, err := net.Listen("tcp4", guestProxyAddress)
	if err != nil {
		return 1, err
	}
	defer listener.Close()
	go serveGuestProxy(listener.(*net.TCPListener), guestProxySocket)

	child := exec.Command(args[0], args[1:]...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = child.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status := exit.Sys().(syscall.WaitStatus)
		if status.Signaled() {
			return 128 + int(status.Signal()), nil
		}
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func serveGuestProxy(listener *net.TCPListener, socket string) {
	for {
		client, err := listener.AcceptTCP()
		if err != nil {
			return
		}
		go relayGuestConnection(client, socket)
	}
}

func relayGuestConnection(client *net.TCPConn, socket string) {
	defer client.Close()
	upstream, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	// A client can half-close immediately after sending a request and still
	// expect a response. Propagate each FIN without losing buffered bytes.
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(upstream, client)
		_ = upstream.(*net.UnixConn).CloseWrite()
	}()
	_, _ = io.Copy(client, upstream)
	_ = client.CloseWrite()
	<-done
}
