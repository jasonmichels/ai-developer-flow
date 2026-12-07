package mcppath

import (
	"context"
	"errors"
	"testing"
)

func TestWSLClientPaths(t *testing.T) {
	mount := func(_ context.Context, drive string) (string, error) {
		if drive == "C:" || drive == "c:" {
			return "/custom/windows/c/", nil
		}
		return "", errors.New("drive unavailable")
	}
	for _, tc := range []struct{ input, want string }{
		{"", ""},
		{"/home/user/a\\b", "/home/user/a\\b"},
		{"/\\linux-name", "/\\linux-name"},
		{"relative\\source", "relative\\source"},
		{"C:relative", "C:relative"},
		{"\\\\wsl.localhost\\Ubuntu\\home\\user\\work tree", "/home/user/work tree"},
		{"//WSL$/uBuNtU/home/user/work tree", "/home/user/work tree"},
		{"\\\\?\\UNC\\wsl$\\Ubuntu\\home", "/home"},
		{"\\\\wsl$\\Ubuntu", "/"},
		{"c:\\", "/custom/windows/c"},
		{"C:/work tree/sub", "/custom/windows/c/work tree/sub"},
		{"\\\\?\\C:\\work tree", "/custom/windows/c/work tree"},
		{"C:\\..\\..\\work tree\\sub", "/custom/windows/c/work tree/sub"},
	} {
		got, err := translate(context.Background(), tc.input, "Ubuntu", mount)
		if err != nil || got != tc.want {
			t.Errorf("translate(%q) = %q, %v; want %q", tc.input, got, err, tc.want)
		}
	}
	for _, input := range []string{"\\\\wsl.localhost\\Debian\\home\\user", "\\\\fileserver\\share", "//wsl$/", "D:/unmounted", "\\\\?\\GLOBALROOT\\Device", "\\\\?\\UNC\\server\\share"} {
		if got, err := translate(context.Background(), input, "Ubuntu", mount); err == nil || got != "" {
			t.Errorf("unexpectedly translated %q to %q", input, got)
		}
	}
}
