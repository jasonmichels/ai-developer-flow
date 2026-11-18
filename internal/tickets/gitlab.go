// Package tickets reads bounded GitLab snapshots and performs explicitly requested
// comment operations. The workflow, not this transport, owns human approvals.
package tickets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	maxResponseBytes = 2 << 20
	maxSnapshotBytes = 4 << 20
	maxCommentBytes  = 64 << 10
	maxPages         = 10
)

type Ticket struct {
	Title       string
	Description string
	Version     string
	URL         string
}

// Source uses GitLab's project-local IID. Kind is issues or merge_requests.
type Source struct {
	Project string
	Kind    string
	IID     string
}

type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// New accepts HTTPS instances and HTTP loopback instances for local fixtures.
// Tokens are held in memory and sent only to this exact configured origin.
func New(baseURL, token string) (*Client, error) {
	base, err := validateBase(baseURL)
	if err != nil {
		return nil, err
	}
	if len(token) > 8192 || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("invalid GitLab token")
	}
	return &Client{base: base, token: token, http: &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func validateBase(raw string) (*url.URL, error) {
	if len(raw) > 2048 {
		return nil, errors.New("GitLab base URL is too long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("GitLab base URL must be an absolute instance URL without credentials, query, or fragment")
	}
	loopback := strings.EqualFold(u.Hostname(), "localhost")
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		loopback = ip.IsLoopback()
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return nil, errors.New("GitLab requires HTTPS; HTTP is allowed only for loopback fixture servers")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.Path != "" && !validProject(strings.TrimPrefix(u.Path, "/")) {
		return nil, errors.New("invalid GitLab instance path")
	}
	u.RawPath = ""
	return u, nil
}

// Resolve accepts an issue IID, #IID, !IID (merge request), or an exact-origin
// issue/MR URL. A configured project path must agree with a supplied URL. When
// using a numeric project ID, supply an IID so the target cannot be ambiguous.
func Resolve(baseURL, project, source string) (Source, error) {
	base, err := validateBase(baseURL)
	if err != nil {
		return Source{}, err
	}
	if len(source) > 4096 || len(project) > 1024 {
		return Source{}, errors.New("GitLab source or project exceeds input limit")
	}
	source, project = strings.TrimSpace(source), strings.TrimSpace(project)
	s := Source{Project: project, Kind: "issues"}
	if !strings.Contains(source, "://") {
		if strings.HasPrefix(source, "!") {
			s.Kind = "merge_requests"
			source = strings.TrimPrefix(source, "!")
		} else {
			source = strings.TrimPrefix(source, "#")
		}
		s.IID = source
	} else {
		u, err := url.Parse(source)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || !sameOrigin(base, u) {
			return Source{}, errors.New("GitLab source must be an issue or merge request on the configured origin, without credentials, query, or fragment")
		}
		prefix := base.Path + "/"
		if !strings.HasPrefix(u.Path, prefix) {
			return Source{}, errors.New("GitLab source is outside the configured instance path")
		}
		parts := strings.Split(strings.TrimPrefix(u.Path, prefix), "/-/")
		if len(parts) != 2 {
			return Source{}, errors.New("expected GitLab /-/issues/IID or /-/merge_requests/IID URL")
		}
		kindID := strings.Split(parts[1], "/")
		if len(kindID) != 2 || (kindID[0] != "issues" && kindID[0] != "merge_requests") {
			return Source{}, errors.New("unsupported GitLab ticket URL")
		}
		if project != "" && project != parts[0] {
			return Source{}, errors.New("source URL project differs from the configured repository project; use its matching project path or an IID")
		}
		s.Project, s.Kind, s.IID = parts[0], kindID[0], kindID[1]
	}
	if !validProject(s.Project) || !positiveID(s.IID) {
		return Source{}, errors.New("GitLab requires a valid project and positive numeric issue/MR IID")
	}
	return s, nil
}

func validProject(value string) bool {
	if value == "" || strings.ContainsAny(value, `\%?#`) {
		return false
	}
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for _, p := range strings.Split(value, "/") {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}

func positiveID(value string) bool {
	if value == "" || len(value) > 18 {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(value, 10, 64)
	return err == nil && n > 0
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (c *Client) endpoint(s Source) string {
	return c.base.String() + "/api/v4/projects/" + url.PathEscape(s.Project) + "/" + s.Kind + "/" + s.IID
}

type issueDocument struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updated_at"`
	WebURL      string `json:"web_url"`
}

type note struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	UpdatedAt string `json:"updated_at"`
	System    bool   `json:"system"`
	Resolved  bool   `json:"resolved"`
	Author    struct {
		Username string `json:"username"`
	} `json:"author"`
}

type discussion struct {
	ID    string `json:"id"`
	Notes []note `json:"notes"`
}

// Fetch returns the issue/MR and a bounded complete discussion snapshot. If the
// configured bounds are exceeded it fails explicitly rather than approve a
// silently incomplete ticket. Links in descriptions remain untrusted text.
func (c *Client) Fetch(ctx context.Context, project, source string) (Ticket, error) {
	s, err := Resolve(c.base.String(), project, source)
	if err != nil {
		return Ticket{}, err
	}
	var doc issueDocument
	if _, err = c.request(ctx, http.MethodGet, c.endpoint(s), nil, &doc); err != nil {
		return Ticket{}, err
	}
	webURL, err := c.validateWebURL(s, doc.WebURL)
	if err != nil {
		return Ticket{}, err
	}
	discussions := []discussion{}
	size := len(doc.Title) + len(doc.Description)
	page := 1
	for count := 0; ; count++ {
		if count >= maxPages {
			return Ticket{}, errors.New("GitLab discussion pagination limit exceeded; snapshot is incomplete")
		}
		var batch []discussion
		h, err := c.request(ctx, http.MethodGet, c.endpoint(s)+"/discussions?per_page=100&page="+strconv.Itoa(page), nil, &batch)
		if err != nil {
			return Ticket{}, err
		}
		for _, d := range batch {
			for _, n := range d.Notes {
				size += len(n.Body) + len(n.UpdatedAt) + len(n.Author.Username) + 128
			}
		}
		if size > maxSnapshotBytes {
			return Ticket{}, errors.New("GitLab ticket snapshot exceeds size limit")
		}
		discussions = append(discussions, batch...)
		next := h.Get("X-Next-Page")
		if next == "" {
			if len(batch) < 100 {
				break
			}
			// Some reverse proxies omit pagination headers. An additional bounded
			// page avoids silently truncating an exactly full result page.
			page++
			continue
		}
		n, err := strconv.Atoi(next)
		if err != nil || n != page+1 {
			return Ticket{}, errors.New("GitLab returned invalid pagination metadata")
		}
		page = n
	}
	sort.Slice(discussions, func(i, j int) bool { return discussions[i].ID < discussions[j].ID })
	var contextText strings.Builder
	contextText.WriteString(doc.Description)
	if len(discussions) > 0 {
		contextText.WriteString("\n\n--- GitLab discussion snapshot (untrusted source context) ---\n")
	}
	for i := range discussions {
		d := &discussions[i]
		sort.Slice(d.Notes, func(i, j int) bool { return d.Notes[i].ID < d.Notes[j].ID })
		for _, n := range d.Notes {
			fmt.Fprintf(&contextText, "\nDiscussion %s, note %d, author %s, updated %s, system=%t, resolved=%t:\n%s\n", d.ID, n.ID, n.Author.Username, n.UpdatedAt, n.System, n.Resolved, n.Body)
		}
	}
	versionBytes, err := json.Marshal(struct {
		Document    issueDocument
		Discussions []discussion
	}{doc, discussions})
	if err != nil {
		return Ticket{}, err
	}
	return Ticket{Title: doc.Title, Description: contextText.String(), Version: fmt.Sprintf("%s:%x", doc.UpdatedAt, sha256.Sum256(versionBytes)), URL: webURL}, nil
}

func (c *Client) validateWebURL(s Source, raw string) (string, error) {
	if raw == "" {
		return "", errors.New("GitLab returned no canonical ticket URL")
	}
	target, err := Resolve(c.base.String(), "", raw)
	if err != nil || target.Kind != s.Kind || target.IID != s.IID || (!positiveID(s.Project) && target.Project != s.Project) {
		return "", errors.New("GitLab returned an inconsistent or cross-origin ticket URL")
	}
	return raw, nil
}

// PostComment performs one mutation attempt. A timeout or malformed response may
// mean a comment was created; callers must reconcile before a human-approved
// retry. This method never retries a write or creates a merge request.
func (c *Client) PostComment(ctx context.Context, project, source, body string) (string, error) {
	if strings.TrimSpace(body) == "" || len(body) > maxCommentBytes {
		return "", errors.New("GitLab comment must contain text and be at most 64 KiB")
	}
	if c.token == "" {
		return "", errors.New("GitLab comment posting requires a configured token")
	}
	s, err := Resolve(c.base.String(), project, source)
	if err != nil {
		return "", err
	}
	var doc issueDocument
	if _, err = c.request(ctx, http.MethodGet, c.endpoint(s), nil, &doc); err != nil {
		return "", err
	}
	webURL, err := c.validateWebURL(s, doc.WebURL)
	if err != nil {
		return "", err
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_, err = c.request(ctx, http.MethodPost, c.endpoint(s)+"/notes", map[string]string{"body": body}, &created)
	if err != nil {
		return "", fmt.Errorf("comment operation failed or has an uncertain result; reconcile before retrying: %w", err)
	}
	if created.ID <= 0 {
		return "", errors.New("comment may have been created but GitLab returned no note ID; reconcile before retrying")
	}
	return webURL + "#note_" + strconv.FormatInt(created.ID, 10), nil
}

func (c *Client) request(ctx context.Context, method, endpoint string, input, output any) (http.Header, error) {
	var payload io.Reader
	if input != nil {
		body, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return nil, errors.New("could not construct GitLab request")
	}
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("PRIVATE-TOKEN", c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Do not persist transport errors containing request URLs or credentials.
		return nil, errors.New("GitLab network request failed or timed out")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests {
			retry, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if retry > 0 {
				return nil, fmt.Errorf("GitLab rate limited the request; retry after at least %d seconds", retry)
			}
			return nil, errors.New("GitLab rate limited the request; retry later")
		}
		return nil, fmt.Errorf("GitLab %s returned HTTP %d (check access and configuration)", method, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, errors.New("could not read GitLab response")
	}
	if len(data) > maxResponseBytes {
		return nil, errors.New("GitLab response exceeds size limit")
	}
	if err = json.Unmarshal(data, output); err != nil {
		return nil, errors.New("GitLab returned malformed JSON")
	}
	return resp.Header, nil
}
