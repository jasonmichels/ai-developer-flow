package pairedreview

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

// Every stage uses these paths, including a Claude executable that exits before
// calling its start callback. Neither path may relabel a stop as bad input.
func TestLaunchRejectionPreservesStopCause(t *testing.T) {
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("started Neon after a rejected launch")
		return "", "", nil
	})
	for _, tc := range []struct {
		name                   string
		err                    error
		shutdown, userCanceled bool
		want                   string
	}{
		{"stage stopped", fmt.Errorf("read interrupted: %w", context.Canceled), false, false, "canceled"},
		{"service shutdown", errors.New("could not read evidence"), true, false, "interrupted"},
		{"bad evidence", errors.New("changed source"), false, false, "failed"},
		{"deadline", context.DeadlineExceeded, false, false, "failed"},
		{"committed cancellation", errors.New("bad evidence"), false, true, "canceled"},
	} {
		for _, fallbackOnly := range []bool{false, true} {
			id := fmt.Sprintf("%s/fallback=%t", tc.name, fallbackOnly)
			t.Run(id, func(t *testing.T) {
				service, stop := context.WithCancel(context.Background())
				defer stop()
				ticket := accept(t, m, db, project, hash, id, false)
				if tc.shutdown {
					stop()
				}
				if tc.userCanceled {
					m.Cancel(ticket.Stage, ticket.RecordID)
				}
				before, fallback := m.GuardLaunch(service, ticket, "prompt", root, func() (func(), error) { return nil, tc.err })
				if !fallbackOnly {
					if _, err := before(); !errors.Is(err, tc.err) {
						t.Fatalf("launch error %v", err)
					}
				}
				fallback()
				waitStatus(t, m, id, tc.want)
			})
		}
	}
}
