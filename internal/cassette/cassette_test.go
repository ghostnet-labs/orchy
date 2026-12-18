package cassette

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func post(t *testing.T, c *http.Client, url, body string) (string, error) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("x-api-key", "sk-ant-api03-secretsecretsecretsecret")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.Header.Get("Content-Type") + " " + string(data), nil
}

func TestRecordThenReplayWithoutNetwork(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_start\ndata: {\"n\":"+string(rune('0'+calls))+"}\n\n")
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "c.json")

	t.Setenv("ORCHY_RECORD", "1")
	rec, err := Open(path, http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: rec}
	first, _ := post(t, c, srv.URL+"/v1/messages?beta=true", `{"model":"claude-opus-5-5","messages":[1]}`)
	second, _ := post(t, c, srv.URL+"/v1/messages?beta=true", `{"model":"claude-opus-5-5","messages":[1,2]}`)
	if err := rec.Save(); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(path)
	if strings.Contains(string(saved), "secret") {
		t.Fatalf("the key reached the cassette:\n%s", saved)
	}

	t.Setenv("ORCHY_RECORD", "")
	srv.Close() // replay must not touch the network
	rep, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c = &http.Client{Transport: rep}
	// Same JSON with its keys in another order still matches.
	got1, err := post(t, c, "https://api.anthropic.com/v1/messages?beta=true", `{"messages":[1],"model":"claude-opus-5-5"}`)
	if err != nil || got1 != first {
		t.Fatalf("replay 1: %q, %v; recorded %q", got1, err, first)
	}
	got2, err := post(t, c, "https://api.anthropic.com/v1/messages?beta=true", `{"model":"claude-opus-5-5","messages":[1,2]}`)
	if err != nil || got2 != second {
		t.Fatalf("replay 2: %q, %v; recorded %q", got2, err, second)
	}
	if rep.Unused() != 0 {
		t.Fatalf("unused: %d", rep.Unused())
	}
	if _, err := post(t, c, "https://api.anthropic.com/v1/messages?beta=true", `{}`); err == nil || !strings.Contains(err.Error(), "past the end") {
		t.Fatalf("a call past the recording: %v", err)
	}
}

func TestChangedRequestFailsWithReRecordMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`[{"method":"POST","url":"/v1/messages","request":"{\"system\":\"You are Kai\"}","status":200,"response":"{}"}]`), 0o644)
	rep, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = post(t, &http.Client{Transport: rep}, "https://api.anthropic.com/v1/messages", `{"system":"You are Kai, the Engineer"}`)
	if err == nil || !strings.Contains(err.Error(), "no longer matches") || !strings.Contains(err.Error(), "ORCHY_RECORD=1") {
		t.Fatalf("got %v", err)
	}
}

func TestMissingCassetteSaysHowToRecord(t *testing.T) {
	_, err := Open(filepath.Join(t.TempDir(), "none.json"), nil)
	if err == nil || !strings.Contains(err.Error(), "ORCHY_RECORD=1") {
		t.Fatalf("got %v", err)
	}
}
