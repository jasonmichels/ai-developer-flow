//go:build !linux

package runner

func providerSandboxAvailable(string, string) bool { return SandboxAvailable() }
