package hands

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ghostnet-labs/orchy/internal/model"
)

// local runs the real runner as a process here, with a scripted SDK, in place
// of a VM.
type local struct {
	l    net.Listener
	cmd  *exec.Cmd
	gone chan struct{}
}

func (m *local) Listen(uint16) (net.Listener, error) { return m.l, nil }
func (m *local) ListenPacket(uint16) (net.PacketConn, error) {
	return net.ListenPacket("udp", "127.0.0.1:0")
}
func (m *local) Gone() <-chan struct{} { return m.gone }
func (m *local) Stop()                 { m.cmd.Process.Kill(); <-m.gone }

type office struct {
	mu    sync.Mutex
	used  []string
	cost  int64
	stop  error
	calls int
}

func (o *office) Allow(context.Context, string) error { o.calls++; return o.stop }
func (o *office) Spent(_ string, _ model.Usage, m int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cost += m
}
func (o *office) Saw(string, []byte) {}
func (o *office) Tools(string) []model.Tool {
	return []model.Tool{{Name: "notice", Description: "x", Schema: []byte(`{"type":"object","properties":{"what":{"type":"string"}}}`)}}
}
func (o *office) Use(_ context.Context, run string, c model.ToolCall) (string, error) {
	o.used = append(o.used, run+" "+c.Name+" "+string(c.Input))
	if strings.Contains(string(c.Input), "bad") {
		return "", fmt.Errorf("not that one")
	}
	return "noted", nil
}

func sh(t *testing.T, dir, script string) string {
	t.Helper()
	c := exec.Command("bash", "-ec", script)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

func setup(t *testing.T, upstream string) (*Hands, *office, string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the runner needs node")
	}
	src, dir, home := t.TempDir(), t.TempDir(), t.TempDir()
	sh(t, src, `git init -q -b main; git config user.name Pat; git config user.email pat@example.com; echo one > a.txt; git add .; git commit -qm "feat: start"`)
	sdk, _ := filepath.Abs("testdata/fake-sdk.mjs")
	o := &office{}
	base := home
	h := New(Config{Dir: dir, From: src, Base: "main", Upstream: upstream, Key: func() (string, error) { return "the-real-key", nil },
		PerTask: true, Start: func(ctx context.Context, task string, logs io.Writer) (Machine, error) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			home := filepath.Join(base, task) // a disk for each, as each VM has
			if err := os.MkdirAll(home, 0o700); err != nil {
				return nil, err
			}
			js := filepath.Join(home, "runner.mjs")
			if err := os.WriteFile(js, runnerJS, 0o600); err != nil {
				return nil, err
			}
			m := &local{l: l, gone: make(chan struct{})}
			m.cmd = exec.Command(node, js)
			m.cmd.Env = append(os.Environ(), "HOME="+home, "ORCHYD=http://"+l.Addr().String(), "ORCHY_SDK="+sdk, "GIT_CONFIG_GLOBAL=/dev/null")
			m.cmd.Stdout, m.cmd.Stderr = logs, logs
			if err := m.cmd.Start(); err != nil {
				return nil, err
			}
			go func() { m.cmd.Wait(); close(m.gone) }()
			return m, nil
		},
		Reset: func(context.Context) error {
			dirs, _ := filepath.Glob(filepath.Join(base, "*"))
			for _, d := range dirs {
				os.RemoveAll(d)
			}
			return nil
		},
	}, o)
	t.Cleanup(h.Stop)
	return h, o, src
}

func job(run, prompt string) Job {
	return Job{Run: run, Task: "T-1", Branch: "orchy/t-1", Start: "main", Model: "claude-opus-5-5", Author: "Kai", Prompt: prompt}
}

func TestATaskGoesInAndItsCommitsComeOut(t *testing.T) {
	h, o, src := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var log []string
	on := func(ev Event) {
		log = append(log, strings.TrimSpace(fmt.Sprint(ev.Type, " ", ev.Name, " ", ev.About, " ", ev.Text, ev.Output, " ", ev.Failed)))
	}
	end, err := h.Code(ctx, job("r1", `RUN cat a.txt
TOOL notice {"what":"hi"}
TOOL notice {"what":"bad"}
RUN echo two >> a.txt && git commit -qam "feat: second"
RUN echo loose > b.txt`), on)
	if err != nil || !end.OK {
		t.Fatalf("%+v %v\n%s", end, err, strings.Join(log, "\n"))
	}
	all := strings.Join(log, "\n")
	for _, want := range []string{"tool_done Bash  one", "noted false", "not that one true"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in:\n%s", want, all)
		}
	}
	if len(o.used) != 2 || o.used[0] != `r1 notice {"what":"hi"}` {
		t.Errorf("room tools: %q", o.used)
	}

	c, err := h.Collect(ctx, "T-1", "main", "orchy/t-1", false)
	if err != nil || c.Commits != 1 || !c.Dirty || c.Added != 1 || len(c.Files) != 1 {
		t.Fatalf("change %+v, %v", c, err)
	}
	if c, err = h.Collect(ctx, "T-1", "main", "orchy/t-1", true); err != nil || c.Commits != 2 || c.Dirty {
		t.Fatalf("rescued change %+v, %v", c, err)
	}
	if got := sh(t, src, "git branch --format='%(refname:short)'"); got != "main" {
		t.Errorf("the person's clone gained %q", got)
	}
	if got := sh(t, h.Repo(), "git log -1 --format='%an <%ae>' orchy/t-1"); got != "Pat <pat@example.com>" {
		t.Errorf("author %q", got)
	}
	if d, err := h.Diff(ctx, "main", "orchy/t-1", 10_000); err != nil || !strings.Contains(d, "+two") {
		t.Errorf("diff %q %v", d, err)
	}
	// A check sees only what was committed, and can't disturb the task's checkout.
	out, code, err := h.Check(ctx, "T-1", "orchy/t-1", "cat a.txt; git log --format=%s origin/main; echo mess > a.txt; exit 3", time.Minute, func([]byte) {})
	if err != nil || code != 3 || out != "one\ntwo\nfeat: start\n" {
		t.Errorf("check: %q %d %v", out, code, err)
	}
	// What it prints is there before it ends, and so is why it ended early.
	first := make(chan string, 9)
	began := time.Now()
	out, code, err = h.Check(ctx, "T-1", "orchy/t-1", "echo here; sleep 30", 2*time.Second, func(b []byte) {
		first <- fmt.Sprint(string(b), time.Since(began) < 2*time.Second)
	})
	if got := <-first; got != "here\ntrue" {
		t.Errorf("the first thing it printed: %q", got)
	}
	if err != nil || code != 137 || !strings.Contains(out, "still running after") || !strings.Contains(<-first, "still running after") {
		t.Errorf("a check over its time: %q %d %v", out, code, err)
	}

	// After a reset the branch comes back from orchyd's copy.
	if err := h.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	log = nil
	if _, err := h.Code(ctx, job("r2", "RUN git log --format=%s -1 && git status --porcelain"), on); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(log, "\n"), "wip: stopped") {
		t.Errorf("the branch was lost:\n%s", strings.Join(log, "\n"))
	}
}

func TestSteerAndStop(t *testing.T) {
	h, _, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var said string
	end, err := h.Code(ctx, job("r1", "RUN true\nSTEER"), func(ev Event) {
		if ev.Type == "tool_done" {
			h.Steer(ctx, "r1", "use tabs")
		}
		said += ev.Text
	})
	if err != nil || !end.OK || said != "steered: use tabs" {
		t.Fatalf("%+v %v said %q", end, err, said)
	}
	run, halt := context.WithCancel(ctx)
	end, err = h.Code(run, job("r2", "RUN true\nHANG"), func(ev Event) {
		if ev.Type == "tool_done" {
			halt()
		}
	})
	if err != nil || !end.Stopped {
		t.Fatalf("stopping gave %+v %v", end, err)
	}
}

func TestModelCallsAreKeyedMeteredAndHeld(t *testing.T) {
	var key string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("X-Api-Key")
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-opus-5-5\",\"usage\":{\"input_tokens\":1000,\"output_tokens\":1}}}\n\n"+
			"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":100}}\n\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer api.Close()
	h, o, _ := setup(t, api.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	call := func(run string) (out Event) {
		t.Helper()
		if _, err := h.Code(ctx, job(run, `MODEL {"model":"claude-opus-5-5","messages":[]}`), func(ev Event) {
			if ev.Type == "tool_done" {
				out = ev
			}
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if ev := call("r1"); ev.Failed || key != "the-real-key" {
		t.Fatalf("%+v with key %q", ev, key)
	}
	if o.cost != 4000+2000 {
		t.Errorf("metered %d micro-dollars", o.cost)
	}
	o.stop = fmt.Errorf("the cap is reached")
	if ev := call("r2"); !ev.Failed || !strings.Contains(ev.Output, "403") || !strings.Contains(ev.Output, "the cap is reached") {
		t.Errorf("past the cap: %+v", ev)
	}
}

func TestTheProxyRefusesWaysAroundTheRules(t *testing.T) {
	for what, body := range map[string]string{
		"a smaller model":            `{"model":"claude-haiku-5-5"}`,
		"a smaller model in case":    `{"Model":"claude-opus-5-5","model":"claude-haiku-5-5"}`,
		"no model":                   `{"MODEL":"claude-opus-5-5"}`,
		"an unpriced model":          `{"model":"claude-opus-99"}`,
		"another provider's model":   `{"model":"gpt-6.3-astra"}`,
		"web fetch":                  `{"model":"claude-opus-5-5","tools":[{"type":"web_fetch_20260318","name":"web_fetch"}]}`,
		"web fetch in case":          `{"model":"claude-opus-5-5","tools":[{"Type":"custom","type":"web_search_20260318"}]}`,
		"a remote MCP server":        `{"model":"claude-opus-5-5","mcp_servers":[{"url":"https://x"}]}`,
		"a remote container":         `{"model":"claude-opus-5-5","container":"c1"}`,
		"a smaller fallback":         `{"model":"claude-opus-5-5","fallbacks":[{"model":"claude-sonnet-5-5"}]}`,
		"an unnamed fallback":        `{"model":"claude-opus-5-5","fallbacks":"default"}`,
		"fast mode":                  `{"model":"claude-opus-5-5","speed":"fast"}`,
		"an image from a URL":        `{"model":"claude-opus-5-5","messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://x"}}]}]}`,
		"a URL inside a tool result": `{"model":"claude-opus-5-5","messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"document","source":{"type":"url","url":"https://x"}}]}]}]}`,
	} {
		if _, err := check([]byte(body), "claude-opus-5-5"); err == nil {
			t.Errorf("%s was let through", what)
		}
	}
	ok := `{"model":"claude-opus-5-5","tools":[{"name":"Bash","input_schema":{}},{"type":"custom","name":"x"},{"type":"tool_search_tool_regex_20251119"}],
		"fallbacks":[{"model":"claude-opus-4-8"}],"messages":[{"role":"assistant","content":[{"type":"tool_use","input":{"source":{"type":"url"}}}]},{"role":"user","content":"hi"}]}`
	if id, err := check([]byte(ok), "claude-opus-5-5"); err != nil || id != "claude-opus-5-5" {
		t.Errorf("an ordinary request: %q %v", id, err)
	}
	// Where the person chose a smaller model, it and its own fallback pass.
	if _, err := check([]byte(`{"model":"claude-sonnet-5-5","fallbacks":[{"model":"claude-sonnet-5"}]}`), "claude-sonnet-5-5"); err != nil {
		t.Errorf("the model the person chose: %v", err)
	}
}

func TestLookupsAreAnsweredNoSuchName(t *testing.T) {
	q := append([]byte{0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 1}, "\x07example\x03com\x00\x00\x01\x00\x01"...)
	opt := append(append([]byte(nil), q...), 0, 0, 41, 16, 0, 0, 0, 0, 0, 0, 0)
	a := noSuchName(opt)
	if len(a) != len(q) || a[0] != 0x12 || a[1] != 0x34 || a[2] != 0x81 || a[3]&0xf != 3 || a[11] != 0 {
		t.Fatalf("answer % x", a)
	}
	for _, bad := range [][]byte{nil, q[:20], a} {
		if noSuchName(bad) != nil {
			t.Errorf("answered % x", bad)
		}
	}
}

func TestGoModulesComeThroughOrchyd(t *testing.T) {
	allowed := []string{"proxy.golang.org"}
	var asked []string
	h := New(Config{Dir: t.TempDir(), Registries: func() []string { return allowed },
		Network: fetch(func(r *http.Request) *http.Response {
			asked = append(asked, r.URL.String())
			res := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("the module")), Request: r}
			switch r.URL.Path {
			case "/big/@v/v1.zip":
				res.StatusCode = 302
				res.Header.Set("Location", "https://storage.googleapis.com/proxy-golang-org-prod/big.zip?Signature=x")
			case "/elsewhere/@v/v1.zip":
				res.StatusCode = 302
				res.Header.Set("Location", "https://storage.googleapis.com/someone-else/big.zip")
			}
			return res
		})}, &office{})
	srv := httptest.NewServer(h.gateway())
	defer srv.Close()
	get := func(path string) (int, string) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := get("/go/github.com/!burnt!sushi/toml/@v/v1.zip"); code != 200 || body != "the module" || asked[0] != "https://proxy.golang.org/github.com/!burnt!sushi/toml/@v/v1.zip" {
		t.Errorf("%d %q, asked %v", code, body, asked)
	}
	if code, body := get("/go/big/@v/v1.zip"); code != 200 || body != "the module" {
		t.Errorf("a large module: %d %q", code, body)
	}
	if code, _ := get("/go/elsewhere/@v/v1.zip"); code != 502 {
		t.Errorf("followed to someone else's files: %d", code)
	}
	allowed = nil
	if code, _ := get("/go/big/@v/v1.zip"); code != 403 {
		t.Errorf("without Go downloads allowed: %d", code)
	}
}

type fetch func(*http.Request) *http.Response

func (f fetch) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestAVMReachesOnlyTheRegistriesItWasGiven(t *testing.T) {
	registry, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	go func() {
		for {
			c, err := registry.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	var dialled string
	h := New(Config{Dir: t.TempDir(), Registries: func() []string { return []string{"registry.npmjs.org"} },
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialled = address
			return net.Dial("tcp", registry.Addr().String())
		}}, &office{})
	srv := httptest.NewServer(http.HandlerFunc(h.connect))
	defer srv.Close()
	ask := func(host string) (string, net.Conn) {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", host, host)
		b := make([]byte, 12)
		io.ReadFull(c, b)
		return string(b), c
	}
	for _, host := range []string{"example.com:443", "registry.npmjs.org:80", "evil.registry.npmjs.org:443", "127.0.0.1:443"} {
		if got, c := ask(host); got != "HTTP/1.1 403" {
			t.Errorf("%s: %s", host, got)
		} else {
			c.Close()
		}
	}
	got, c := ask("registry.npmjs.org:443")
	defer c.Close()
	fmt.Fprint(c, "hello")
	rest := make([]byte, 0, 64)
	for buf := make([]byte, 64); !strings.HasSuffix(string(rest), "hello"); {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := c.Read(buf)
		if rest = append(rest, buf[:n]...); err != nil {
			t.Fatalf("%q: %v", rest, err)
		}
	}
	if got != "HTTP/1.1 200" || dialled != "registry.npmjs.org:443" {
		t.Errorf("%s, dialled %s", got, dialled)
	}
	for addr, ok := range map[string]bool{"104.16.0.1:443": true, "192.168.1.1:443": false, "127.0.0.1:443": false, "10.77.0.1:443": false, "[::1]:443": false, "100.64.1.1:443": false, "169.254.1.1:443": false} {
		if err := publicOnly("tcp", addr, nil); (err == nil) != ok {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

func TestATasksNextRunCarriesOnItsSession(t *testing.T) {
	h, _, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	say := func(run string) (said string) {
		if _, err := h.Code(ctx, job(run, "SESSION"), func(ev Event) {
			if ev.Type == "text" {
				said = ev.Text
			}
		}); err != nil {
			t.Fatal(err)
		}
		return said
	}
	if a, b := say("r1"), say("r2"); a != "new" || b != "resumed" {
		t.Errorf("%q, then %q", a, b)
	}
}

func TestALongRunIsSummedUpWhereItWasAskedTo(t *testing.T) {
	h, _, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	j, got := job("r1", "COMPACT"), ""
	j.CompactAt = 200_000
	if _, err := h.Code(ctx, j, func(ev Event) {
		if ev.Type == "text" || ev.Type == "compacted" {
			got += fmt.Sprintf("%s%s %d %d ", ev.Type, ev.Text, ev.Before, ev.After)
		}
	}); err != nil || got != "textat 233000 0 0 compacted 198000 24000 " {
		t.Errorf("%q %v", got, err)
	}
}

func TestAttachedFilesAreInTheMachine(t *testing.T) {
	h, _, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	j, got := job("r1", `RUN cat "$HOME/attachments/a.txt" "$HOME/attachments/b-c.txt"`), ""
	j.Files = []File{{"a.txt", []byte("one ")}, {"b-c.txt", []byte("two")}}
	if _, err := h.Code(ctx, j, func(ev Event) { got += ev.Output }); err != nil || got != "one two" {
		t.Errorf("%q %v", got, err)
	}
}

func TestEachTaskHasItsOwnMachine(t *testing.T) {
	h, _, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(id, task, prompt string) (out string) {
		j := job(id, prompt)
		j.Task, j.Branch = task, "orchy/"+strings.ToLower(task)
		if _, err := h.Code(ctx, j, func(ev Event) { out += ev.Output }); err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("r1", "T-1", "RUN echo broken > $HOME/mess")
	if got := run("r2", "T-2", "RUN ls $HOME"); strings.Contains(got, "mess") {
		t.Errorf("T-2 saw what T-1 left: %s", got)
	}
	if got := run("r3", "T-1", "RUN cat $HOME/mess"); !strings.Contains(got, "broken") {
		t.Errorf("T-1 lost its machine: %s", got)
	}
}

func TestARunGoesBackToAnEarlierStep(t *testing.T) {
	h, _, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(id, prompt string, back Point) (said []string) {
		j := job(id, prompt)
		j.Back = back
		if _, err := h.Code(ctx, j, func(ev Event) { said = append(said, ev.Text+strings.TrimSpace(ev.Output)) }); err != nil {
			t.Fatal(err)
		}
		return said
	}
	run("r1", "RUN echo two > a.txt; echo new > b.txt\nRUN git add -A; git commit -qm later; echo three > a.txt\nRUN rm b.txt", Point{})
	got := strings.Join(run("r2", "SESSION\nRUN cat a.txt b.txt; git log --oneline | wc -l; git status --porcelain | wc -l", Point{"r1", 1}), "|")
	if !strings.Contains(got, "resumed at u1, apart") || !strings.Contains(strings.Join(strings.Fields(got), " "), "two new 1 2") {
		t.Errorf("after step 1: %q", got)
	}
	got = strings.Join(run("r3", "SESSION\nRUN cat a.txt b.txt; git log --oneline | wc -l", Point{"r1", 2}), "|")
	if !strings.Contains(strings.Join(strings.Fields(got), " "), "three new 2") {
		t.Errorf("after step 2: %q", got)
	}
	if got := strings.Join(run("r4", "SESSION", Point{"r1", 9}), "|"); !strings.Contains(got, "isn't kept any more") {
		t.Errorf("a step there never was: %q", got)
	}
}
