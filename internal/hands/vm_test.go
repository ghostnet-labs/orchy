package hands

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// The real thing, on demand: ORCHY_VM=linux or macos. It needs the golden
// image (images/build.sh) and a few GB of memory, and spends nothing.
func TestARealVMReachesOnlyOrchyd(t *testing.T) {
	kind, ok := map[string]pb.Isolation{"linux": pb.Isolation_ISOLATION_LINUX_VM, "macos": pb.Isolation_ISOLATION_MACOS_VM}[os.Getenv("ORCHY_VM")]
	if !ok {
		t.Skip("set ORCHY_VM=linux or macos to boot a real VM")
	}
	src := t.TempDir()
	sh(t, src, `git init -q -b main; echo one > a.txt; git add .; git commit -qm "feat: start"`)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	h := New(InVM(Config{Upstream: api.URL, Dir: dir, From: src, Base: "main", Key: func() (string, error) { return "k", nil }}, "test-"+os.Getenv("ORCHY_VM"), kind, nil), &office{})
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
		log, _ := os.ReadFile(dir + "/vm.log")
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
}
