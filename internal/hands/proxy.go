package hands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"

	"github.com/ghostnet-labs/orchy/internal/model"
)

// proxy passes the harness's model calls to Anthropic with the real key, which
// never enters the VM. Anything in the VM can call it, so it only lets through
// what the harness needs: it is the VM's one way out, and it spends money.
type proxy struct {
	upstream string
	key      func() (string, error)
	allow    func(r *http.Request) error       // may this run make a call now?
	model    func() string                     // the one the person gave its agent
	saw      func(body []byte)                 // a call that is passed on
	spent    func(u model.Usage, micros int64) // what a call cost
	client   http.RoundTripper                 // nil for the network
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	count := r.URL.Path == "/v1/messages/count_tokens"
	if r.Method != http.MethodPost || (r.URL.Path != "/v1/messages" && !count) {
		refuse(w, http.StatusNotFound, "not_found_error", "orchy passes on only model calls")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		refuse(w, http.StatusRequestEntityTooLarge, "request_too_large", err.Error())
		return
	}
	id, err := check(body, p.model())
	if err != nil {
		refuse(w, http.StatusForbidden, "permission_error", "orchy: "+err.Error())
		return
	}
	if err := p.allow(r); err != nil {
		refuse(w, http.StatusForbidden, "permission_error", "orchy: "+err.Error())
		return
	}
	if p.saw != nil && strings.HasSuffix(r.URL.Path, "/messages") {
		p.saw(body)
	}
	key, err := p.key()
	if err != nil {
		refuse(w, http.StatusForbidden, "permission_error", "orchy: "+err.Error())
		return
	}
	to, err := url.Parse(p.upstream)
	if err != nil {
		refuse(w, http.StatusInternalServerError, "api_error", err.Error())
		return
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	(&httputil.ReverseProxy{
		Transport: p.client,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(to)
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Accept-Encoding") // so the usage below can be read
			pr.Out.Header.Set("X-Api-Key", key)
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil { // else the run was stopped mid-call
				log.Printf("the model API: %v", err)
			}
			w.WriteHeader(http.StatusBadGateway)
		},
		ModifyResponse: func(resp *http.Response) error {
			if !count && resp.StatusCode == http.StatusOK {
				resp.Body = &meter{ReadCloser: resp.Body, id: id, spent: p.spent}
			}
			return nil
		},
	}).ServeHTTP(w, r)
}

func refuse(w http.ResponseWriter, status int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Should-Retry", "false")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": msg}})
}

// clientTools are the tool types that run in the VM. Every other typed tool
// runs on Anthropic's servers, and could carry data past the VM's lockdown
// (fetching a URL) or spend on another model.
var clientTools = []string{"bash_", "text_editor_", "memory_", "tool_search_"}

// object is a JSON object by its exact keys. Decoding into a struct would also
// take "Model" for "model", and so could read a request differently from the API.
type object map[string]json.RawMessage

func (o object) text(key string) string {
	var s string
	json.Unmarshal(o[key], &s)
	return s
}

func (o object) empty(key string) bool {
	s := string(bytes.TrimSpace(o[key]))
	return s == "" || s == "null" || s == "[]"
}

// check reads a request the way the API will, and refuses what would get
// around the crew's rules. It returns the model asked for.
func check(body []byte, chosen string) (string, error) {
	var q object
	if err := json.Unmarshal(body, &q); err != nil {
		return "", fmt.Errorf("unreadable request: %v", err)
	}
	usable := func(o object) error {
		id := o.text("model")
		if !strings.HasPrefix(id, "claude-") {
			return fmt.Errorf("%q is not a Claude model", id)
		}
		if err := model.CheckModel(id); err != nil {
			return err
		}
		if model.BelowOpus(id) && !model.BelowOpus(chosen) {
			return fmt.Errorf("%s is a smaller model than this agent was given", id)
		}
		if v := o.text("speed"); (v != "" && v != "standard") || (v == "" && !o.empty("speed")) {
			return fmt.Errorf("that speed costs more than orchy counts")
		}
		return nil
	}
	if err := usable(q); err != nil {
		return "", err
	}
	var tools, fallbacks []object
	if !q.empty("tools") && json.Unmarshal(q["tools"], &tools) != nil {
		return "", fmt.Errorf("unreadable tools")
	}
	for _, t := range tools {
		kind := t.text("type")
		ok := kind == "custom" || (kind == "" && t.empty("type"))
		for _, prefix := range clientTools {
			ok = ok || strings.HasPrefix(kind, prefix)
		}
		if !ok {
			return "", fmt.Errorf("the tool %s runs outside the VM", kind)
		}
	}
	for _, key := range []string{"mcp_servers", "container"} {
		if !q.empty(key) {
			return "", fmt.Errorf("%s runs outside the VM", key)
		}
	}
	if !q.empty("fallbacks") {
		if json.Unmarshal(q["fallbacks"], &fallbacks) != nil {
			return "", fmt.Errorf("name the fallback models")
		}
		for _, f := range fallbacks {
			if err := usable(f); err != nil {
				return "", err
			}
		}
	}
	for _, key := range []string{"messages", "system"} {
		var v any
		if !q.empty(key) && (json.Unmarshal(q[key], &v) != nil || fetches(v)) {
			return "", fmt.Errorf("content fetched from a URL goes around the VM's network")
		}
	}
	return q.text("model"), nil
}

// fetches reports whether any content block has a source the API would fetch.
func fetches(v any) bool {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			if fetches(x) {
				return true
			}
		}
	case map[string]any:
		if src, ok := v["source"].(map[string]any); ok && src["type"] == "url" {
			return true
		}
		if v["type"] == "tool_use" {
			return false // its input is the model's data, not content blocks
		}
		return fetches(v["content"])
	}
	return false
}

// meter watches a response go by and reports what it cost once it ends, even
// when it is cut short: what had been used by then is still billed.
type meter struct {
	io.ReadCloser
	id    string
	spent func(model.Usage, int64)
	line  []byte
	usage map[string]json.RawMessage
	once  sync.Once
}

func (m *meter) Read(b []byte) (int, error) {
	n, err := m.ReadCloser.Read(b)
	for _, c := range b[:n] {
		if c != '\n' {
			m.line = append(m.line, c)
			continue
		}
		m.take(m.line)
		m.line = m.line[:0]
	}
	if err != nil {
		m.finish()
	}
	return n, err
}

func (m *meter) Close() error {
	m.finish()
	return m.ReadCloser.Close()
}

// take reads one line: a server-sent event, or a whole plain response. Later
// figures replace earlier ones, since a stream's counts are running totals.
func (m *meter) take(line []byte) {
	line = bytes.TrimPrefix(bytes.TrimSpace(line), []byte("data:"))
	if !bytes.Contains(line, []byte(`"usage"`)) {
		return
	}
	var ev struct {
		Type, Model    string
		Usage, Message json.RawMessage
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	if ev.Type == "message_start" {
		if json.Unmarshal(ev.Message, &ev) != nil {
			return
		}
	} else if ev.Type != "message_delta" && ev.Type != "message" {
		return
	}
	if ev.Model != "" {
		m.id = ev.Model
	}
	var u map[string]json.RawMessage
	if json.Unmarshal(ev.Usage, &u) != nil {
		return
	}
	if m.usage == nil {
		m.usage = map[string]json.RawMessage{}
	}
	for k, v := range u {
		if string(v) != "null" {
			m.usage[k] = v
		}
	}
}

func (m *meter) finish() {
	m.once.Do(func() {
		m.take(m.line)
		if m.usage == nil {
			return
		}
		all, _ := json.Marshal(m.usage)
		if u, micros, ok := model.Meter(m.id, all); ok {
			m.spent(u, micros)
		}
	})
}
