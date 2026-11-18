package tickets

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResolveSourceBoundary(t *testing.T) {
	for _, tc := range []struct {
		project, input, kind, iid string
	}{
		{"team/repo", "42", "issues", "42"},
		{"team/repo", "#42", "issues", "42"},
		{"team/repo", "!7", "merge_requests", "7"},
		{"team/repo", "https://gitlab.example/team/repo/-/issues/42", "issues", "42"},
		{"", "https://gitlab.example/team/repo/-/merge_requests/7", "merge_requests", "7"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			s, err := Resolve("https://gitlab.example", tc.project, tc.input)
			if err != nil || s.Project != "team/repo" || s.Kind != tc.kind || s.IID != tc.iid {
				t.Fatalf("got %+v, %v", s, err)
			}
		})
	}
	for _, source := range []string{
		"0", "-1", "1; rm -rf /", "", "1/notes", "//evil.example/team/repo/-/issues/1",
		"https://evil.example/team/repo/-/issues/1",
		"http://gitlab.example/team/repo/-/issues/1",
		"https://gitlab.example.evil/team/repo/-/issues/1",
		"https://gitlab.example/other/repo/-/issues/1",
		"https://token@gitlab.example/team/repo/-/issues/1",
		"https://gitlab.example/team/repo/-/issues/1?token=secret",
		"https://gitlab.example/team/repo/-/issues/1#note_1",
		"https://gitlab.example/team/repo/-/issues/1/notes",
		"https://gitlab.example/team/%2e%2e/-/issues/1",
	} {
		if _, err := Resolve("https://gitlab.example", "team/repo", source); err == nil {
			t.Errorf("accepted unsafe or ambiguous source %q", source)
		}
	}
	for _, base := range []string{"http://gitlab.example", "https://u:p@gitlab.example", "https://gitlab.example?token=x", "file:///tmp/gitlab", "https://gitlab.example/../api"} {
		if _, err := New(base, ""); err == nil {
			t.Errorf("accepted unsafe base %q", base)
		}
	}
	if _, err := New("https://gitlab.example", "secret\r\nInjected: true"); err == nil {
		t.Fatal("accepted header injection token")
	}
}

func TestInstanceSubpathAndEncodedProject(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.RequestURI, "/gitlab/api/v4/projects/team%2Fsub%2Frepo/merge_requests/7") {
			t.Errorf("project not escaped as one API path segment: %s", r.RequestURI)
		}
		if strings.Contains(r.URL.Path, "/discussions") {
			fmt.Fprint(w, "[]")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"title": "MR title", "description": "context", "updated_at": "v1", "web_url": srv.URL + "/gitlab/team/sub/repo/-/merge_requests/7"})
	}))
	defer srv.Close()
	c, err := New(srv.URL+"/gitlab", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Fetch(context.Background(), "team/sub/repo", "!7")
	if err != nil || got.Title != "MR title" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestFetchDiscussionSnapshotVersionChanges(t *testing.T) {
	var updated atomic.Bool
	var requests atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("PRIVATE-TOKEN") != "test-token" {
			t.Error("missing provider token")
		}
		if strings.HasSuffix(r.URL.Path, "/discussions") {
			if r.URL.Query().Get("per_page") != "100" {
				t.Error("missing bounded page size")
			}
			if r.URL.Query().Get("page") == "1" {
				w.Header().Set("X-Next-Page", "2")
				fmt.Fprint(w, `[{"id":"a","notes":[{"id":4,"body":"Please clarify threshold","updated_at":"n1","author":{"username":"owner"}}]}]`)
				return
			}
			body := "$100 inclusive"
			if updated.Load() {
				body = "$200 inclusive"
			}
			json.NewEncoder(w).Encode([]map[string]any{{"id": "b", "notes": []map[string]any{{"id": 5, "body": body, "updated_at": "n2", "author": map[string]string{"username": "owner"}}}}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"title": "Shipping", "description": "Original request", "updated_at": "same-ticket-time", "web_url": srv.URL + "/team/repo/-/issues/42"})
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "test-token")
	first, err := c.Fetch(context.Background(), "team/repo", "42")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.Description, "Original request") || !strings.Contains(first.Description, "Please clarify threshold") || !strings.Contains(first.Description, "$100 inclusive") {
		t.Fatalf("incomplete snapshot: %s", first.Description)
	}
	updated.Store(true)
	second, err := c.Fetch(context.Background(), "team/repo", "42")
	if err != nil {
		t.Fatal(err)
	}
	if first.Version == second.Version {
		t.Fatal("discussion change did not change source version")
	}
	if requests.Load() != 6 {
		t.Fatalf("wrong pagination request count: %d", requests.Load())
	}
}

func TestNoRedirectOrSecretDisclosure(t *testing.T) {
	var leaked atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Add(1)
		fmt.Fprint(w, "{}")
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/receive", http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	c, _ := New(source.URL, "should-stay-private")
	_, err := c.Fetch(context.Background(), "team/repo", "1")
	if err == nil || leaked.Load() != 0 {
		t.Fatalf("redirect followed: err=%v requests=%d", err, leaked.Load())
	}
	if strings.Contains(err.Error(), "should-stay-private") {
		t.Fatal("token in error")
	}
}

func TestCommentExactlyOneMutationAndCopyFidelity(t *testing.T) {
	var posts atomic.Int32
	var fail atomic.Bool
	var srv *httptest.Server
	wantBody := "Please clarify scope.\nLiteral `$(do-not-run)` & <script> are text."
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			if r.Header.Get("Content-Type") != "application/json" || !strings.HasSuffix(r.URL.Path, "/notes") {
				t.Error("wrong mutation target or encoding")
			}
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["body"] != wantBody {
				t.Errorf("comment changed: %+v, %v", body, err)
			}
			if fail.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, "private-token-do-not-display")
				return
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"id":901}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"web_url": srv.URL + "/team/repo/-/issues/42"})
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "test-token")
	link, err := c.PostComment(context.Background(), "team/repo", "42", wantBody)
	if err != nil || link != srv.URL+"/team/repo/-/issues/42#note_901" || posts.Load() != 1 {
		t.Fatalf("comment result: %s, %v, attempts=%d", link, err, posts.Load())
	}
	fail.Store(true)
	_, err = c.PostComment(context.Background(), "team/repo", "42", wantBody)
	if err == nil || !strings.Contains(err.Error(), "reconcile") || strings.Contains(err.Error(), "private-token-do-not-display") || posts.Load() != 2 {
		t.Fatalf("write retry or unsafe error: %v, attempts=%d", err, posts.Load())
	}
}

func TestReadFailuresNeverProducePartialTicket(t *testing.T) {
	for _, mode := range []string{"forbidden", "rate", "huge", "malformed", "cross-origin-canonical", "pagination-loop", "too-many-pages"} {
		t.Run(mode, func(t *testing.T) {
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "forbidden":
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprint(w, "secret-content")
					return
				case "rate":
					w.Header().Set("Retry-After", "12")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				case "huge":
					fmt.Fprint(w, strings.Repeat("x", maxResponseBytes+1))
					return
				case "malformed":
					fmt.Fprint(w, "not-json")
					return
				case "cross-origin-canonical":
					fmt.Fprint(w, `{"web_url":"https://evil.example/team/repo/-/issues/1"}`)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/discussions") {
					if mode == "pagination-loop" {
						w.Header().Set("X-Next-Page", "1")
					} else {
						page, _ := strconv.Atoi(r.URL.Query().Get("page"))
						w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
					}
					fmt.Fprint(w, "[]")
					return
				}
				json.NewEncoder(w).Encode(map[string]string{"web_url": srv.URL + "/team/repo/-/issues/1"})
			}))
			defer srv.Close()
			c, _ := New(srv.URL, "test-token")
			got, err := c.Fetch(context.Background(), "team/repo", "1")
			if err == nil || got.Version != "" {
				t.Fatalf("failure produced partial ticket: %+v, %v", got, err)
			}
			if strings.Contains(err.Error(), "secret-content") {
				t.Fatal("response data leaked into error")
			}
			if mode == "rate" && !strings.Contains(err.Error(), "12 seconds") {
				t.Errorf("rate limit guidance missing: %v", err)
			}
		})
	}
}

func TestCanceledFetchAndDisconnectedPost(t *testing.T) {
	c, _ := New("http://127.0.0.1:1", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Fetch(ctx, "team/repo", "1"); err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := c.PostComment(context.Background(), "team/repo", "1", "draft only"); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("disconnected write was not rejected before network use: %v", err)
	}
}
