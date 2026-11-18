//go:build !darwin && !linux

package workspace

import (
	"context"
	"errors"
)

func (m *Manager) Acquire(context.Context, string) (func(), error) {
	return nil, errors.New("workspace locking is supported on macOS and Linux only")
}
