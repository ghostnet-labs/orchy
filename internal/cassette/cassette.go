// Package cassette records model calls once and replays them in tests, with
// no tokens and no network (PLAN: Testing). It sits at the HTTP layer, so the
// same recordings cover orchy's own provider calls and the Agent SDK's calls
// that reach orchyd's model proxy.
//
// A cassette replays its calls in order; a request that no longer matches its
// recording fails with a message saying to re-record. Set ORCHY_RECORD=1 to
// record against the real provider instead. Request headers (where the keys
// are) are never written, and key-shaped strings in bodies are scrubbed.
package cassette

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type Interaction struct {
	Method      string `json:"method"`
	URL         string `json:"url"` // path and query; the host is the provider's
	Request     string `json:"request"`
	Status      int    `json:"status"`
	ContentType string `json:"content_type,omitempty"`
	Response    string `json:"response"`
}

type Transport struct {
	path   string
	record bool
	next   http.RoundTripper

	mu   sync.Mutex
	recs []Interaction
	pos  int
}

// Open loads the cassette at path for replay, or with ORCHY_RECORD=1 starts a
// new recording that sends calls through next and is written by Save.
func Open(path string, next http.RoundTripper) (*Transport, error) {
	t := &Transport{path: path, next: next, record: os.Getenv("ORCHY_RECORD") == "1"}
	if t.record {
		if next == nil {
			return nil, fmt.Errorf("cassette %s: recording needs a real transport", path)
		}
		return t, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cassette %s: %w (record it with ORCHY_RECORD=1)", path, err)
	}
	if err := json.Unmarshal(data, &t.recs); err != nil {
		return nil, fmt.Errorf("cassette %s: %w", path, err)
	}
	return t, nil
}

// Recording reports whether calls go to the real provider.
func (t *Transport) Recording() bool { return t.record }

// Unused is the number of recorded calls not yet replayed.
func (t *Transport) Unused() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.record {
		return 0
	}
	return len(t.recs) - t.pos
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}
	url := req.URL.RequestURI()
	if t.record {
		return t.recordCall(req, url, body)
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	n := t.pos + 1
	if t.pos >= len(t.recs) {
		return nil, fmt.Errorf("cassette %s: call %d (%s %s) is past the end of the recording; re-record with ORCHY_RECORD=1", t.path, n, req.Method, url)
	}
	rec := t.recs[t.pos]
	if rec.Method != req.Method || rec.URL != url {
		return nil, fmt.Errorf("cassette %s: call %d is %s %s, recorded %s %s; re-record with ORCHY_RECORD=1", t.path, n, req.Method, url, rec.Method, rec.URL)
	}
	if got := canonical(scrub(body)); got != canonical(rec.Request) {
		return nil, fmt.Errorf("cassette %s: call %d's request no longer matches the recording (%s); re-record with ORCHY_RECORD=1", t.path, n, firstDiff(canonical(rec.Request), got))
	}
	t.pos++
	h := http.Header{}
	if rec.ContentType != "" {
		h.Set("Content-Type", rec.ContentType)
	}
	return &http.Response{
		Status: http.StatusText(rec.Status), StatusCode: rec.Status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: h, Body: io.NopCloser(strings.NewReader(rec.Response)), ContentLength: int64(len(rec.Response)), Request: req,
	}, nil
}

func (t *Transport) recordCall(req *http.Request, url string, body []byte) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	t.mu.Lock()
	t.recs = append(t.recs, Interaction{
		Method: req.Method, URL: url, Request: scrub(body),
		Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), Response: scrub(data),
	})
	t.mu.Unlock()
	return resp, nil
}

// Save writes a recording to disk; in replay mode it does nothing.
func (t *Transport) Save() error {
	if !t.record {
		return nil
	}
	t.mu.Lock()
	data, err := json.MarshalIndent(t.recs, "", "  ")
	t.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(t.path, append(data, '\n'), 0o644)
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(data))
	return data, nil
}

var keyShaped = regexp.MustCompile(`sk-(ant-)?[A-Za-z0-9_-]{16,}`)

func scrub(b []byte) string { return keyShaped.ReplaceAllString(string(b), "[scrubbed]") }

// canonical re-encodes JSON with sorted keys, so field order doesn't matter.
func canonical(s string) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return s
	}
	out, _ := json.Marshal(v)
	return string(out)
}

func firstDiff(want, got string) string {
	i := 0
	for i < len(want) && i < len(got) && want[i] == got[i] {
		i++
	}
	clip := func(s string) string {
		start, end := max(i-30, 0), min(i+30, len(s))
		return s[start:end]
	}
	return fmt.Sprintf("at byte %d: recorded …%s… now …%s…", i, clip(want), clip(got))
}
