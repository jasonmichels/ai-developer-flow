//go:build !linux

package runner

import "context"

func readNativeClaudeLogin(ctx context.Context, _ string) ([]byte, error) {
	return readClaudeKeychain(ctx)
}
