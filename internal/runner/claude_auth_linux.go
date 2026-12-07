package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Open the fixed filename relative to the selected user's actual .claude
// directory. Neither path component may redirect to another credential store.
func readNativeClaudeLogin(ctx context.Context, home string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := os.OpenFile(filepath.Join(home, ".claude"), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	const filename = ".credentials.json"
	fd, err := syscall.Openat(int(dir.Fd()), filename, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), filename)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("expected a user-owned regular Claude credential file")
	}
	if info.Size() > claudeCredentialLimit {
		return nil, errors.New("Claude credential file is oversized")
	}
	// Check the actual bytes as well as the stat size in case of concurrent edits.
	body, err := io.ReadAll(io.LimitReader(file, claudeCredentialLimit+1))
	if err != nil || len(body) > claudeCredentialLimit {
		clear(body)
		return nil, errors.New("could not read bounded Claude credentials")
	}
	return body, nil
}
