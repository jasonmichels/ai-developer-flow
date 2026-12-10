package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"developeragent/internal/demo"
	"developeragent/internal/runner"
	"developeragent/internal/store"
	"developeragent/internal/web"
	"developeragent/internal/workflow"
)

func main() {
	var err error
	code := 0
	switch {
	case len(os.Args) > 1 && os.Args[1] == "sandbox-proxy-exec":
		code, err = runner.RunSandboxProxyExec(os.Args[2:])
	case len(os.Args) > 1 && os.Args[1] == "sandbox-check-exec":
		code, err = runner.RunSandboxCheckExec(os.Args[2:])
	default:
		err = run()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "engineer:", workflow.Redact(err.Error()))
		code = 1
	}
	os.Exit(code)
}
func run() error {
	command := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}
	if command == "native" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runNative(ctx, args, os.Stdout, os.Stderr)
	}
	if command == "neon" {
		return runNeonConfig(args, os.Stdout, os.Stderr)
	}
	if command == "mcp" || command == "setup" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if command == "setup" {
			return runSetup(args, os.Stdout, os.Stderr)
		}
		return runMCP(ctx, args, os.Stdout, os.Stderr)
	}
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	data := f.String("data", ".local", "Private data directory (SQLite, worktrees, auth token)")
	addr := f.String("addr", "127.0.0.1:8747", "Loopback dashboard address")
	fixture := f.String("fixture", "testdata/fixture-repo", "Fixture source directory for demo")
	confirm := f.Bool("confirm", false, "Explicitly apply expired-log cleanup; prune defaults to dry-run")
	implementer := f.String("implementer", "codex", "Demo role direction: codex or claude")
	if err := f.Parse(args); err != nil {
		return err
	}
	if command != "serve" && command != "doctor" && command != "demo" && command != "prune" {
		return errors.New("usage: engineer [setup --user|mcp|neon|serve|doctor|demo|prune|native] [-data directory]")
	}
	dir, err := filepath.Abs(*data)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return err
	}
	s, err := store.Open(filepath.Join(dir, "engineering.db"))
	if err != nil {
		return err
	}
	defer s.Close()
	e := workflow.New(s, dir)
	e.UseLiveAdapters()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if command == "doctor" {
		b, _ := json.MarshalIndent(e.Capabilities(ctx), "", "  ")
		fmt.Println(string(b))
		return nil
	}
	lockCtx, lockCancel := context.WithTimeout(ctx, time.Second)
	release, err := e.Workspaces.Acquire(lockCtx, dir)
	lockCancel()
	if err != nil {
		return fmt.Errorf("another instance owns this data directory: %w", err)
	}
	defer release()
	if command == "prune" {
		settings, er := e.Settings()
		if er != nil {
			return er
		}
		count, er := s.PruneRunLogs(time.Now().Add(-time.Duration(settings.RetentionDays)*24*time.Hour), *confirm)
		if er != nil {
			return er
		}
		mode := "would expire"
		if *confirm {
			mode = "expired"
		}
		fmt.Printf("%s raw run/check logs for %d completed tasks; approval records and final results retained.\n", mode, count)
		return nil
	}
	if command == "demo" {
		t, err := demo.Run(ctx, e, *fixture, filepath.Join(dir, "demo-repositories"), *implementer)
		if err != nil {
			return err
		}
		fmt.Printf("SIMULATED agents; real fixture tests. Task %s: %s\n", t.ID, t.State)
		fmt.Printf("Inspect the complete audit trail: engineer serve -data %q\n", dir)
		return nil
	}
	if err = loopback(*addr); err != nil {
		return err
	}
	token, err := authToken(dir)
	if err != nil {
		return err
	}
	handler, err := web.New(e, token)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = e.Recover(); err != nil {
		return err
	}
	e.Start(ctx)
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	fmt.Printf("AI Engineering Lead: http://%s\nSign-in token: read %s\nLocal-only. Scope and plan approvals are required for every real task.\n", listener.Addr(), filepath.Join(dir, "auth-token"))
	err = server.Serve(listener)
	stop()
	e.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func loopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("dashboard must bind to an explicit loopback IP, e.g. 127.0.0.1:8747; remote exposure is not supported")
	}
	return nil
}
func authToken(dir string) (string, error) {
	path := filepath.Join(dir, "auth-token")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return "", errors.New("auth-token must be a regular file readable only by its owner")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		token := strings.TrimSpace(string(b))
		if len(token) < 32 {
			return "", errors.New("invalid stored auth token")
		}
		return token, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(token + "\n")
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	return token, closeErr
}
