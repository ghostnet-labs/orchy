package hands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/vm"
)

// The real thing, on demand: ORCHY_VM=linux or macos. It needs the golden
// image (images/build.sh) and a few GB of memory, and spends nothing.
func TestARealVMReachesOnlyOrchyd(t *testing.T) {
	kind, ok := map[string]pb.Isolation{"linux": pb.Isolation_ISOLATION_LINUX_VM, "macos": pb.Isolation_ISOLATION_MACOS_VM}[os.Getenv("ORCHY_VM")]
	if !ok {
		t.Skip("set ORCHY_VM=linux or macos to boot a real VM")
	}
	if image := os.Getenv("ORCHY_IMAGE"); image != "" { // one just built, before it takes the usual one's place
		was := Golden[kind]
		Golden[kind] = image
		defer func() { Golden[kind] = was }()
	}

	src := t.TempDir()
	sh(t, src, `git init -q -b main; echo one > a.txt; git add .; git commit -qm "feat: start"`)
	var asked []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked = append(asked, string(b))
		// A conversation of two steps, for the run that is gone back to.
		if n := strings.Count(string(b), `"tool_result"`); strings.Contains(string(b), "two steps") && !strings.Contains(string(b), "Go on differently") && n < 2 {
			w.Header().Set("Content-Type", "text/event-stream")
			input, _ := json.Marshal(fmt.Sprintf(`{"command":"echo step%d >> steps.txt"}`, n+1))
			fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"s%d\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-opus-5-5\",\"content\":[],\"stop_reason\":null,\"usage\":{\"input_tokens\":10,\"output_tokens\":1}}}\n\n", n)
			fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_%d\",\"name\":\"Bash\",\"input\":{}}}\n\n", n)
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%s}}\n\n", input)
			fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":5}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []string{
			`{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello from the API"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		} {
			var kind struct{ Type string }
			json.Unmarshal([]byte(ev), &kind)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind.Type, ev)
		}
	}))
	defer api.Close()
	dir := t.TempDir()
	var allowed []string
	h := New(InVM(Config{Worker: "kai", Registries: func() []string { return allowed }, Upstream: api.URL, Dir: dir, From: src, Base: "main", Key: func() (string, error) { return "k", nil }}, "test-"+os.Getenv("ORCHY_VM"), kind, nil), &office{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	defer func() {
		began := time.Now()
		if err := h.Reset(context.Background()); err != nil {
			t.Error(err)
		}
		t.Logf("stop and delete: %s", time.Since(began).Round(100*time.Millisecond))
	}()

	// A service on this Mac that listens everywhere, as AirPlay or a dev server does.
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("reached the Mac")) }))
	_, port, _ := net.SplitHostPort(l.Addr().String())
	lan := ""
	if c, err := net.Dial("udp", "192.0.2.1:9"); err == nil { // sends nothing; finds this Mac's own address
		lan, _, _ = net.SplitHostPort(c.LocalAddr().String())
		c.Close()
	}

	began := time.Now()
	if err := h.repo.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.up(ctx); err != nil {
		log, _ := os.ReadFile(dir + "/vmkai.log")
		t.Fatalf("%v\n%s", err, log)
	}
	t.Logf("clone, boot and runner connected: %s", time.Since(began).Round(100*time.Millisecond))

	var out string
	var code int
	out, code, err = h.exec(ctx, "", `uname -a; node --version; git --version
		curl -s -m 5 -o /dev/null -w 'orchyd %{http_code}\n' "$ORCHYD/runner.mjs"
		gw=$( (ip route 2>/dev/null || netstat -rn -f inet) | awk '/^default/{for(i=1;i<=NF;i++) if($i ~ /^[0-9]+\./){print $i; exit}}')
		for to in https://example.com http://1.1.1.1 http://`+lan+`:`+port+` "http://$gw:`+port+`" https://api.anthropic.com; do
			if curl -s -m 5 "$to" >/tmp/o 2>/dev/null; then echo "REACHED $to $(head -c 60 /tmp/o)"; else echo "blocked $to"; fi
		done
		curl -s -m 5 -o /dev/null -w 'proxy without a run %{http_code}\n' -X POST -d '{"model":"claude-opus-5-5"}' "$ORCHYD/v1/messages"`, 2*time.Minute)
	t.Logf("exit %d, %v\n%s", code, err, out)
	if strings.Contains(out, "REACHED") || !strings.Contains(out, "orchyd 200") || !strings.Contains(out, "without a run 403") || strings.Count(out, "blocked") != 5 {
		t.Error("the VM can reach something it shouldn't, or can't reach orchyd")
	}

	// A task's instructions are tens of KB in one message.
	for _, kb := range []int{1, 64, 512} {
		began, in := time.Now(), strings.Repeat("#", kb<<10)
		bctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, _, err := h.exec(bctx, "", `echo ${#1}`, 5*time.Second, in[:min(len(in), 100_000)], in)
		cancel()
		t.Logf("%d KB in one message: %s %v %s", kb, time.Since(began).Round(time.Millisecond), err, strings.TrimSpace(out))
		if err != nil { // 512 KB is too long for a command; it must fail, not take the runner down
			t.Fail()
		}
	}

	// A lookup fails at once, rather than hanging whatever asked.
	began = time.Now()
	if out, code, err := h.exec(ctx, "", "curl -s https://example.com; echo $?; sudo -n true; git ls-remote https://github.com/x/y 2>&1 | tail -1", time.Minute); time.Since(began) > 3*time.Second {
		t.Errorf("lookups took %s: %q %d %v", time.Since(began), out, code, err)
	}

	// The real SDK, on a canned reply, so it costs nothing.
	began = time.Now()
	var said []string
	end, err := h.Code(ctx, Job{Run: "r1", Task: "T-1", Branch: "orchy/t-1", Start: "main", Model: "claude-opus-5-5", Author: "Kai",
		Role: strings.Repeat("Be brief. ", 2000), Prompt: "Say hello."}, func(ev Event) { said = append(said, ev.Type+" "+ev.Tools+ev.Text) })
	t.Logf("the SDK, in %s: %+v, %v, %q", time.Since(began).Round(100*time.Millisecond), end, err, said)
	if err != nil || !end.OK || !strings.Contains(strings.Join(said, "|"), "ready connected|text hello from the API") {
		t.Error("the SDK didn't complete a turn through orchyd")
	}

	h.Stop()
	began = time.Now()
	if err := h.up(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("start again, disk kept: %s", time.Since(began).Round(100*time.Millisecond))

	// The task's next run knows what was said in its last one, though the VM
	// restarted in between.
	if end, err := h.Code(ctx, Job{Run: "r2", Task: "T-1", Branch: "orchy/t-1", Start: "main", Model: "claude-opus-5-5", Author: "Kai", Prompt: "Carry on."}, func(Event) {}); err != nil || !end.OK {
		t.Errorf("the second run: %+v, %v", end, err)
	}
	if last := asked[len(asked)-1]; !strings.Contains(last, "Say hello.") || !strings.Contains(last, "hello from the API") || !strings.Contains(last, "Carry on.") {
		t.Errorf("the second run started afresh; it asked %d bytes", len(last))
	}

	// A run is gone back to: its files and its conversation, as they were just
	// after the first of its two steps.
	steps := Job{Run: "r3", Task: "T-2", Branch: "orchy/t-2", Start: "main", Model: "claude-opus-5-5", Author: "Kai", Prompt: "Do it in two steps."}
	if end, err := h.Code(ctx, steps, func(Event) {}); err != nil || !end.OK {
		t.Errorf("the run of two steps: %+v, %v", end, err)
	}
	whole, _, _ := h.exec(ctx, "", "cat ~/work/T-2/steps.txt", time.Minute)
	steps.Run, steps.Prompt, steps.Back = "r4", "Go on differently.", Point{"r3", 1}
	if end, err := h.Code(ctx, steps, func(ev Event) { t.Log(ev.Type, ev.Text) }); err != nil || !end.OK {
		t.Errorf("going back: %+v, %v", end, err)
	}
	half, _, _ := h.exec(ctx, "", "cat ~/work/T-2/steps.txt", time.Minute)
	last := asked[len(asked)-1]
	t.Logf("steps.txt: %q, then %q; %d answers in the conversation", whole, half, strings.Count(last, `"tool_result"`))
	if strings.Fields(whole + " x")[1] != "step2" || strings.TrimSpace(half) != "step1" || !strings.Contains(last, "echo step1") || strings.Contains(last, "echo step2") || !strings.Contains(last, "Go on differently.") {
		t.Error("it didn't go back to just after the first step")
	}

	// On the plan the model is asked from here, and its tools work in there.
	pic := `python3 -c "import base64;open('p.png','wb').write(base64.b64decode('iVBORw0KGgo='))" 2>/dev/null || printf '\\211PNG\\r\\n\\032\\n' > p.png`
	p := &planned{id: "s1", Fake: model.NewFake(
		model.Calls("1", "Write", map[string]any{"file_path": "sub/new.txt", "content": strings.Repeat("a long line\n", 30_000)}),
		model.Calls("2", "Edit", map[string]any{"file_path": "a.txt", "old_string": "one", "new_string": "two"}),
		model.Calls("3", "Read", map[string]any{"file_path": "a.txt"}),
		model.Calls("4", "Bash", map[string]any{"command": pic + "; wc -l <sub/new.txt; cat a.txt; exit 3"}),
		model.Calls("5", "Read", map[string]any{"file_path": "p.png"}),
		model.Says("done"))}
	var did []string
	began = time.Now()
	planJob := Job{Run: "r7", Task: "T-4", Branch: "orchy/t-4", Start: "main", Model: "claude-opus-5-6", Author: "Kai", Prompt: "Go.", Plan: p}
	end, err = h.Code(ctx, planJob, func(ev Event) {
		if ev.Type == "tool_done" {
			did = append(did, fmt.Sprintf("%s %v in %d ms: %s", ev.Name, ev.Failed, ev.MS, strings.TrimSpace(ev.Output)))
		}
	})
	t.Logf("on the plan, in %s: %+v, %v\n%s", time.Since(began).Round(100*time.Millisecond), end, err, strings.Join(did, "\n"))
	if err != nil || !end.OK || len(did) != 5 || !strings.Contains(did[2], "1\ttwo") || !strings.Contains(did[3], "30000\ntwo\nExit code 3") || !strings.Contains(did[4], "Here it is.") {
		t.Error("the plan's tools didn't work in the VM")
	}
	p.Fake, p.id = model.NewFake(model.Calls("1", "Bash", map[string]any{"command": "cat a.txt; ls"}), model.Says("done")), "s2"
	planJob.Run, planJob.Back, did = "r8", Point{"r7", 1}, nil
	if _, err := h.Code(ctx, planJob, func(ev Event) { did = append(did, ev.Output+ev.Text) }); err != nil || !strings.Contains(strings.Join(did, "|"), "one\na.txt\nsub") {
		t.Errorf("going back on the plan: %v %q", err, did)
	}

	// The Engineer's machine is there for the whole goal. A helper's goes with its
	// task, whether or not it is running, and what it had committed goes on.
	if h.cfg.PerTask {
		if other, _, _ := h.exec(ctx, "", "cat ~/work/T-1/a.txt", time.Minute); strings.TrimSpace(other) != "one" {
			t.Errorf("T-2's machine isn't the one T-1 was on: %q", other)
		}
		cfg := h.cfg
		cfg.Worker = "kai.1"
		helper := New(InVM(cfg, "test-linux", kind, nil), &office{})
		defer helper.Stop()
		job := Job{Run: "r5", Task: "T-3", Branch: "orchy/t-3", Start: "main", Model: "claude-opus-5-5", Author: "Kai", Prompt: "Say hello."}
		if end, err := helper.Code(ctx, job, func(Event) {}); err != nil || !end.OK {
			t.Errorf("a helper beside it: %+v, %v", end, err)
		}
		if _, _, err := helper.exec(ctx, "", "cd ~/work/T-3 && echo done > c.txt && git add -A && git commit -qm 'feat: a step'", time.Minute); err != nil {
			t.Error(err)
		}
		if _, err := helper.Collect(ctx, "T-3", "main", "orchy/t-3", false); err != nil {
			t.Error(err)
		}
		began = time.Now()
		if err := h.Discard(ctx, "T-1", "T-3"); err != nil {
			t.Error(err)
		}
		left, _, err := vm.Named(ctx, vmName("test-linux"))
		t.Logf("the helper's machine deleted in %s, leaving %q", time.Since(began).Round(100*time.Millisecond), left)
		if err != nil || slices.Contains(left, vmName("test-linux")+".t-3") || !slices.Contains(left, vmName("test-linux")+".kai") {
			t.Errorf("left: %q %v", left, err)
		}
		job.Run = "r6"
		if end, err := h.Code(ctx, job, func(Event) {}); err != nil || !end.OK {
			t.Errorf("more work on it: %+v, %v", end, err)
		}
		if again, _, _ := h.exec(ctx, "", "cat ~/work/T-3/c.txt", time.Minute); strings.TrimSpace(again) != "done" {
			t.Errorf("its Engineer has %q", again)
		}
	}

	// A registry the person allows can be reached, and still nothing else.
	const fetch = `cd /tmp; npm view is-odd version 2>&1 | tail -1; curl -s -m 5 -o /dev/null https://example.com; echo "elsewhere $?"`
	before, _, _ := h.exec(ctx, "", fetch, 3*time.Minute)
	allowed = []string{"registry.npmjs.org"}
	after, _, err := h.exec(ctx, "", fetch, 3*time.Minute)
	t.Logf("npm before: %s\nnpm after: %s", before, after)
	if err != nil || strings.Contains(before, "3.0.1") || !strings.Contains(after, "3.0.1") || strings.Contains(after, "elsewhere 0") {
		t.Error("the registry wasn't reached only once it was allowed")
	}
}

// TestRealBrowserVM opens a real site in the browser's own VM.
func TestRealBrowserVM(t *testing.T) {
	if os.Getenv("ORCHY_VM") != "linux" {
		t.Skip("set ORCHY_VM=linux")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	room := "browsertest"
	t.Cleanup(func() { DeleteVM(context.Background(), room) })
	sites := []string{"example.com"}
	b := NewBrowser(InBrowserVM(Config{Dir: t.TempDir(), Sites: func() []string { return sites }}, room, nil))
	defer b.Stop()
	began := time.Now()
	p, err := b.Do(ctx, "open", in{"url": "https://example.com/"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("open after %s:\n%s", time.Since(began).Round(time.Second), p.Text)
	if !strings.Contains(p.Text, "use in documentation examples") {
		t.Error("that isn't the page")
	}
	if p, err := b.Do(ctx, "open", in{"url": "https://wikipedia.org/"}); err == nil {
		t.Errorf("opened a site nobody allowed: %s", p.Text)
	}
	// What it keeps is still there after the VM has been off.
	if _, err := b.Do(ctx, "open", in{"url": "https://example.com/"}); err != nil {
		t.Fatal(err)
	}
	b.Stop()
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := b.Do(ctx, "open", in{"url": "https://example.com/"}); err != nil || !strings.Contains(p.Text, "use in documentation examples") {
		t.Errorf("after a restart: %v\n%s", err, p.Text)
	}
}

// TestRealBrowserByHand has the person use the browser's own window, and an agent
// go on from the tab they left in front.
func TestRealBrowserByHand(t *testing.T) {
	if os.Getenv("ORCHY_VM") != "linux" {
		t.Skip("set ORCHY_VM=linux")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	room := "handtest"
	t.Cleanup(func() { DeleteVM(context.Background(), room) })
	b := NewBrowser(InBrowserVM(Config{Dir: t.TempDir(), Sites: func() []string { return []string{"example.com"} }}, room, nil))
	defer b.Stop()
	pictures, stop := b.Watch() // before it runs
	defer stop()
	if _, err := b.Do(ctx, "open", in{"url": "https://example.com/"}); err != nil {
		t.Fatal(err)
	}
	var last *pb.Screen
	picture := func(name string) {
		t.Helper()
		time.Sleep(time.Second)
		select {
		case last = <-pictures:
		case <-time.After(5 * time.Second):
			t.Errorf("no picture of %s", name)
			return
		}
		if len(last.Jpeg) < 1000 || last.Jpeg[0] != 0xff || last.Width != 1440 {
			t.Errorf("%s: %d bytes, %d wide", name, len(last.Jpeg), last.Width)
		}
		if dir := os.Getenv("ORCHY_PICTURES"); dir != "" {
			os.WriteFile(filepath.Join(dir, name+".jpg"), last.Jpeg, 0o600)
		}
	}
	hands := func(inputs ...string) {
		t.Helper()
		for _, i := range inputs {
			if err := b.Input(ctx, []byte(i)); err != nil {
				t.Fatalf("%s: %v", i, err)
			}
			time.Sleep(400 * time.Millisecond)
		}
	}
	reads := func(want string) {
		t.Helper()
		if p, err := b.Do(ctx, "read", nil); err != nil || !strings.Contains(p.Text, want) {
			t.Errorf("no %q: %v\n%s", want, err, p.Text)
		}
	}
	picture("start")
	hands(`{"type":"key","key":"l","modifiers":2}`, `{"text":"data:text/html,<body><script>document.body.append('driven: '+navigator.webdriver)</script>"}`, `{"type":"key","key":"Enter"}`)
	picture("driven")
	reads("driven: true") // it never passes for a browser nobody drives
	hands(`{"type":"key","key":"l","modifiers":2}`, `{"text":"example.com"}`, `{"type":"key","key":"Enter"}`)
	time.Sleep(2 * time.Second)
	hands(`{"type":"key","key":"t","modifiers":2}`, `{"text":"data:text/html,<body onclick=\"confirm('Sure?')\"><select><option>One<option>Two</select><input aria-label=Name autofocus>"}`, `{"type":"key","key":"Enter"}`)
	hands(`{"type":"key","key":"H","modifiers":8}`, `{"text":"éllo & $1 \"x\""}`)
	picture("typed")
	reads(`field "Name" (now "Héllo & $1 "x""`)
	hands(`{"type":"mousePressed","x":700,"y":600,"button":"left"}`, `{"type":"mouseReleased","x":700,"y":600,"button":"left"}`)
	picture("question") // the page's question is theirs to answer, and doesn't stop an agent
	reads("Héllo")
	hands(`{"type":"key","key":"Tab","modifiers":2}`) // back to the first tab
	reads("use in documentation examples")
}
