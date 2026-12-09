package pairedreview

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// retryWrite only retries a conditional SQL transition, never a provider call.
// A zero-row first write is a normal lost CAS. A zero-row retry after an error
// is ambiguous (the earlier write may have committed); never authorize launch.
func retryWrite(parent context.Context, write func(context.Context) (sql.Result, error)) (int64, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var last error
	for i := 0; i < 4; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After((40 * time.Millisecond) << uint(i-1)):
			}
		}
		r, err := write(ctx)
		if err == nil {
			var n int64
			n, err = r.RowsAffected()
			if err == nil {
				if n == 0 && last != nil {
					return 0, last
				}
				return n, nil
			}
		}
		last = err
	}
	return 0, last
}

type writeOutcome string

const (
	claimUnknown  writeOutcome = "claim"
	finishUnknown writeOutcome = "finish"
	canceledWrite writeOutcome = "canceled"
	stoppedWrite  writeOutcome = "interrupted"
)

func (w writeOutcome) status() (string, string) {
	switch w {
	case claimUnknown:
		return "unavailable", "The worker could not confirm its claim. No provider call was made and no automatic retry will run."
	case canceledWrite:
		return "canceled", "The review was canceled before its state could be saved."
	case stoppedWrite:
		return "interrupted", "The review service stopped before its state could be saved. No automatic retry."
	default:
		return "unavailable", "The worker exited without a confirmed terminal write. Its result is unavailable. No automatic retry."
	}
}

func recoveryKey(t Ticket) [32]byte {
	b, _ := json.Marshal([]any{t.Stage, t.RecordID, t.Attempt, t.InputHash, t.owner})
	return sha256.Sum256(b)
}

func (m *Manager) outcomePath(key [32]byte) string {
	return filepath.Join(m.root, "paired-review", "write-failures", fmt.Sprintf("%x", key))
}

func (m *Manager) readWriteOutcome(t Ticket) (writeOutcome, error) {
	key := recoveryKey(t)
	m.mu.Lock()
	local := m.localFailure[key]
	m.mu.Unlock()
	if local != "" {
		return local, nil
	}
	b, err := readPrivateMarker(m.outcomePath(key), 32)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	switch w := writeOutcome(b); w {
	case claimUnknown, finishUnknown, canceledWrite, stoppedWrite:
		return w, nil
	}
	return "", errors.New("invalid worker outcome")
}

// Normal runs create no markers. On exceptional exits retain only an enum in a
// private atomic file, so lookup from any MCP process is truthful even while
// the original service still owns its process lock. Never retain model data.
func (m *Manager) rememberWriteOutcome(t Ticket, w writeOutcome) {
	key := recoveryKey(t)
	path := m.outcomePath(key)
	if err := publishWriteOutcome(path, w); err != nil {
		m.mu.Lock()
		if m.localFailure == nil {
			m.localFailure = make(map[[32]byte]writeOutcome)
		}
		m.localFailure[key] = w
		m.mu.Unlock()
	}
}

func publishWriteOutcome(path string, w writeOutcome) error {
	return publishPrivateMarker(path, string(w), false)
}

func (m *Manager) finishWorker(db *sql.DB, t Ticket, from, state, actual, report, reason string) {
	if err := m.finish(context.Background(), db, t, from, state, actual, report, reason); err != nil {
		w := finishUnknown
		switch state {
		case "canceled":
			w = canceledWrite
		case "interrupted":
			w = stoppedWrite
		}
		m.rememberWriteOutcome(t, w)
	}
}
