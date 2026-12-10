package pairedreview

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// HoldUntilStart orders a local service Close (which cancels ctx under mu)
// against the actual process start. The cross-process record lease is already
// held; stop requests use that same lease. No lock is held for the model run.
func HoldUntilStart(ctx context.Context, mu *sync.Mutex, lease func()) (func(), error) {
	mu.Lock()
	if err := ctx.Err(); err != nil {
		mu.Unlock()
		lease()
		return nil, err
	}
	return func() { mu.Unlock(); lease() }, nil
}

// RejectLaunch preserves the cause of a stop before the optional worker
// starts. A committed cancellation already owns its terminal row.
func (m *Manager) RejectLaunch(service context.Context, t *Ticket, err error, reason string) {
	switch {
	case service.Err() != nil:
		m.endPending(t, "interrupted", "Review service stopped before launch. No automatic retry.")
	case errors.Is(err, context.Canceled):
		m.endPending(t, "canceled", "Review stopped before launch.")
	default:
		m.endPending(t, "failed", reason)
	}
}

// GuardLaunch shares the formal stage's final input and state check. The
// fallback is called after Claude returns, including failures before BeforeStart.
func (m *Manager) GuardLaunch(service context.Context, t *Ticket, prompt, path string, check func() (func(), error)) (beforeStart func() (func(), error), fallback func()) {
	if t == nil || t.owner == "" {
		return check, func() {}
	}
	var claimed atomic.Bool
	run := func(decide bool) (func(), error) {
		release, err := check()
		if decide {
			if err == nil {
				m.Dispatch(t, prompt, path)
			} else {
				m.RejectLaunch(service, t, err, "The stage could not confirm the review input and state at launch.")
			}
		}
		return release, err
	}
	return func() (func(), error) { return run(claimed.CompareAndSwap(false, true)) }, func() {
		if claimed.CompareAndSwap(false, true) {
			if release, _ := run(true); release != nil {
				release()
			}
		}
	}
}
