// Package mcppath translates Windows client paths at a WSL-hosted MCP boundary.
package mcppath

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
)

// Normalize leaves native and relative paths to the receiving service's
// ordinary validation. Windows aliases must have the same identity as the
// corresponding Linux path before processing request IDs and check contracts.
func Normalize(ctx context.Context, value *string) error {
	distro := os.Getenv("WSL_DISTRO_NAME")
	if runtime.GOOS != "linux" || distro == "" || *value == "" {
		return nil
	}
	native, err := translate(ctx, *value, distro, mountedDrive)
	if err == nil {
		*value = native
	}
	return err
}

func translate(ctx context.Context, value, distro string, mount func(context.Context, string) (string, error)) (string, error) {
	slashed := strings.ReplaceAll(value, "\\", "/")
	unc := strings.HasPrefix(value, "\\\\") || strings.HasPrefix(value, "//")
	if unc && strings.HasPrefix(slashed, "//?/") {
		slashed = slashed[4:]
		unc = len(slashed) >= 4 && strings.EqualFold(slashed[:4], "UNC/")
		if unc {
			slashed = "//" + slashed[4:]
		} else if !isDrivePath(slashed) {
			return "", errors.New("unsupported Windows device path")
		}
	}
	if unc {
		host, share, _ := strings.Cut(slashed[2:], "/")
		name, rest, _ := strings.Cut(share, "/")
		if (!strings.EqualFold(host, "wsl.localhost") && !strings.EqualFold(host, "wsl$")) || !strings.EqualFold(name, distro) {
			return "", fmt.Errorf("UNC path must select the current WSL distribution %q on wsl.localhost or wsl$", distro)
		}
		return path.Clean("/" + rest), nil
	}
	if !isDrivePath(slashed) {
		return value, nil
	}
	root, err := mount(ctx, slashed[:2])
	if err != nil {
		return "", err
	}
	// Parent traversal on Windows stops at the drive root.
	return path.Join(root, path.Clean("/"+slashed[3:])), nil
}

func isDrivePath(path string) bool {
	return len(path) >= 3 && path[1:3] == ":/" && strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(path[0]))
}

func mountedDrive(ctx context.Context, drive string) (string, error) {
	// Ask this distribution for its mounted drive root. This respects custom
	// automount settings and keeps user-provided filenames out of command arguments.
	out, err := exec.CommandContext(ctx, "/usr/bin/wslpath", "-u", drive+"/").Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("Windows drive %s is unavailable in this WSL distribution", drive)
	}
	root := strings.TrimSuffix(string(out), "\n")
	if !path.IsAbs(root) {
		return "", errors.New("wslpath did not return an absolute Linux drive mount")
	}
	return root, nil
}
