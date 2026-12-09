package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestNeonConfigCanonicalProjectAndReversal(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	first, other := t.TempDir(), t.TempDir()
	for _, c := range []struct {
		action, project string
		expected        bool
	}{{"status", first, false}, {"enable", first, true}, {"status", first, true}, {"status", other, false}, {"disable", first, false}, {"status", first, false}} {
		var out bytes.Buffer
		if e := runNeonConfig([]string{c.action, "--project", c.project, "--data", data}, &out, &out); e != nil {
			t.Fatal(e)
		}
		var status struct {
			Enabled     bool
			ModelCalled bool `json:"model_called"`
			Model       string
			Project     string
		}
		if e := json.Unmarshal(out.Bytes(), &status); e != nil {
			t.Fatal(e)
		}
		if status.ModelCalled || status.Enabled != c.expected || status.Model != "gemini-4-neon-high" || status.Project != c.project {
			t.Fatalf("%s: %s", c.action, out.String())
		}
	}
}
