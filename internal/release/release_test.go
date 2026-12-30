package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ghostnet-labs/orchy/internal/programs"
)

func TestReleasesHaveAnOrder(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{{"v2026.12.30", "v2026.12.29.3", true}, {"v2026.12.29.10", "v2026.12.29.9", true}, {"v2027.01.01", "v2026.12.31", true}, {"v2026.12.30", "v2026.12.30", false},
		{"v2026.12.29", "v2026.12.29.2", false}, {"v2026.12.30", Checkout, false}, {"", "v2026.12.30", false}, {"nightly", "v2026.12.30", false}} {
		if newer(x.a, x.b) != x.want {
			t.Errorf("%s after %s: %v", x.a, x.b, !x.want)
		}
	}
}

// github has one release, whose orchyd is a script.
func github(t *testing.T, tag, orchyd string, digest string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "orchyd"), []byte("#!/bin/sh\n"+orchyd+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := programs.Pack(&b, dir, filepath.Join(dir, "none")); err != nil {
		t.Fatal(err)
	}
	if digest == "" {
		digest = fmt.Sprintf("sha256:%x", sha256.Sum256(b.Bytes()))
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"tag_name":%q,"assets":[{"name":"orchy.tar.gz","browser_download_url":%q,"digest":%q}]}`, tag, srv.URL+"/file", digest)
	})
	mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) { w.Write(b.Bytes()) })
	return srv.URL + "/latest"
}

func updater(t *testing.T, from string) (u *Updater, swapped, told chan string, busy *atomic.Bool) {
	swapped, told, busy = make(chan string, 9), make(chan string, 9), &atomic.Bool{}
	return &Updater{Running: "v2026.12.29", Dir: filepath.Join(t.TempDir(), "update"), from: from, every: 20 * time.Millisecond,
		Quiet:   func(context.Context) bool { return !busy.Load() },
		Copy:    func(_ context.Context, path string) error { return os.WriteFile(path, []byte("rooms"), 0o600) },
		Swap:    func(_, tag string) error { swapped <- tag; return nil },
		Tell:    func(_, title, body string) { told <- title + ". " + body },
		Settled: func() {},
	}, swapped, told, busy
}

func gets(t *testing.T, what string, ch chan string) string {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(20 * time.Second):
		t.Fatalf("%s never came", what)
		return ""
	}
}

func TestAReleaseWaitsForTheAgents(t *testing.T) {
	u, swapped, _, busy := updater(t, github(t, "v2026.12.30", "echo v2026.12.30", ""))
	busy.Store(true)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go u.Run(ctx)
	for i := 0; i < 500 && u.Status().State != "waiting"; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if st := u.Status(); st.State != "waiting" || st.Tag != "v2026.12.30" || len(swapped) > 0 {
		t.Fatalf("%+v, %d swaps", st, len(swapped))
	}
	busy.Store(false)
	if got := gets(t, "the update", swapped); got != "v2026.12.30" {
		t.Errorf("became %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(u.Dir, "rooms.tar.gz")); string(b) != "rooms" {
		t.Error("the rooms weren't copied first")
	}
}

func TestAReleaseThatCannotBeRightStaysAway(t *testing.T) {
	for name, x := range map[string]struct{ orchyd, digest, says string }{
		"it doesn't start":       {"exit 1", "", "it doesn't start"},
		"it is something else":   {"echo v2025.01.01", "", "v2025.01.01"},
		"it didn't arrive whole": {"echo v2026.12.30", "sha256:00", ""},
		"GitHub gives no digest": {"echo v2026.12.30", "none", ""},
	} {
		t.Run(name, func(t *testing.T) {
			u, swapped, told, _ := updater(t, github(t, "v2026.12.30", x.orchyd, x.digest))
			ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
			defer stop()
			u.Run(ctx)
			if len(swapped) > 0 {
				t.Error("it was put in place")
			}
			if x.says != "" {
				if said := gets(t, "the news", told); !strings.Contains(said, x.says) || len(told) > 0 {
					t.Errorf("told %q, and %d more", said, len(told))
				}
				if st := u.Status(); st.State != Back || st.Tag != "v2026.12.30" {
					t.Errorf("%+v", st)
				}
			}
		})
	}
}

func TestAReleaseThatDidNotHoldIsNotTriedAgain(t *testing.T) {
	u, swapped, told, _ := updater(t, github(t, "v2026.12.30", "echo v2026.12.30", ""))
	os.MkdirAll(u.Dir, 0o700)
	if err := Note(u.Dir, Last{Tag: "v2026.12.30", State: Back, Why: "it stopped"}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	u.Run(ctx)
	if len(swapped) > 0 || len(told) != 1 {
		t.Errorf("%d swaps, told %d times", len(swapped), len(told))
	}
	u.from = github(t, "v2026.12.31", "echo v2026.12.31", "")
	ctx, stop = context.WithCancel(t.Context())
	defer stop()
	go u.Run(ctx)
	if got := gets(t, "the next one", swapped); got != "v2026.12.31" {
		t.Errorf("became %s", got)
	}
}
