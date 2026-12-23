package hands

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestAnImageIsForWhatTheRepositoryNeeds(t *testing.T) {
	tree := "100644 blob aaa\tgo.mod\n100644 blob bbb\tweb/package-lock.json\n100644 blob ccc\ttui/it's/Cargo.lock\n" +
		"100644 blob ddd\tinternal/testdata/x/go.mod\n100644 blob eee\tREADME.md\n100644 blob fff\trequirements-dev.txt"
	names := func(steps []step) (out []string) {
		for _, s := range steps {
			out = append(out, s.name)
		}
		return out
	}
	key, steps := plan(tree, []string{"go install x@latest"}, Registries, "g")
	if got := names(steps); !slices.Equal(got, []string{"npm", "Go", "Rust", "Python", "go install x@latest"}) {
		t.Errorf("steps: %q", got)
	}
	if strings.Contains(steps[1].script, "testdata") || !strings.Contains(steps[2].script, `cd "$CODE"/'tui/it'\''s'`) {
		t.Errorf("Go: %s\nRust: %s", steps[1].script, steps[2].script)
	}
	for _, s := range steps {
		if out, err := exec.Command("bash", "-n", "-c", s.script).CombinedOutput(); err != nil {
			t.Errorf("%s isn't a script: %s", s.name, out)
		}
	}

	again := func(tree string, setup, registries []string, golden string) string {
		k, _ := plan(tree, setup, registries, golden)
		return k
	}
	setup := []string{"go install x@latest"}
	if again(strings.Replace(tree, "blob eee", "blob e2e", 1), setup, Registries, "g") != key {
		t.Error("a change to the README builds it again")
	}
	for what, k := range map[string]string{
		"a lock file":      again(strings.Replace(tree, "blob bbb", "blob b2b", 1), setup, Registries, "g"),
		"the setup":        again(tree, nil, Registries, "g"),
		"the golden image": again(tree, setup, Registries, "g2"),
		"what is allowed":  again(tree, setup, []string{"registry.npmjs.org"}, "g"),
		"the Rust version": again(tree+"\n100644 blob abc\ttui/rust-toolchain.toml", setup, Registries, "g"),
	} {
		if k == key {
			t.Errorf("a change to %s doesn't build it again", what)
		}
	}
	if k, _ := plan("100644 blob eee\tREADME.md", nil, Registries, "g"); k != "" {
		t.Error("a repository that needs nothing gets an image")
	}
}

// The real thing, on demand, with ORCHY_VM=linux. ORCHY_REPO=<clone> builds it
// for that repository and says how long that takes.
func TestARealVMStartsWithWhatTheRepositoryNeeds(t *testing.T) {
	if os.Getenv("ORCHY_VM") != "linux" {
		t.Skip("set ORCHY_VM=linux")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	src, setup := os.Getenv("ORCHY_REPO"), []string{"sudo apt-get install -y -qq hello >/dev/null", "echo no such luck; false"}
	mine := src != ""
	if mine {
		setup = []string{"go install github.com/zricethezav/gitleaks/v8@latest"}
	} else {
		src = t.TempDir()
		sh(t, src, `git init -q -b main
			mkdir web rs
			printf '{"name":"w","version":"1.0.0","dependencies":{"is-odd":"3.0.1"}}' > web/package.json
			(cd web && npm install --package-lock-only --silent --no-audit)
			printf 'module x\n\ngo 1.24\n\nrequire rsc.io/quote v1.5.2\n' > go.mod
			printf 'package main\n\nimport "rsc.io/quote"\n\nfunc main() { println(quote.Hello()) }\n' > main.go
			go mod tidy 2>/dev/null
			printf '[package]\nname = "r"\nversion = "0.1.0"\nedition = "2024"\n\n[dependencies]\nitoa = "1"\n' > rs/Cargo.toml
			mkdir rs/src; echo 'fn main() { println!("{}", itoa::Buffer::new().format(7)); }' > rs/src/main.rs
			(cd rs && PATH="$PATH:/opt/homebrew/opt/rustup/bin" cargo generate-lockfile -q)
			echo 'six==1.17.0' > requirements.txt
			git add .; git commit -qm "feat: start"`)
	}
	room := "imagetest"
	t.Cleanup(func() {
		if err := DeleteVM(context.Background(), room); err != nil {
			t.Error(err)
		}
	})
	var said []string
	allowed := Registries
	cfg := Config{Dir: t.TempDir(), Worker: "kai", From: src, Base: "main", Registries: func() []string { return allowed },
		Setup: func() []string { return setup }, Say: func(s string) { said = append(said, s) }}
	h := New(InVM(cfg, room, pb.Isolation_ISOLATION_LINUX_VM, nil), &office{})
	defer h.Stop()
	began := time.Now()
	if err := h.Warm(ctx, "T-1"); err != nil {
		b, _ := os.ReadFile(filepath.Join(cfg.Dir, "vm-image.log"))
		t.Fatalf("%v\n%s\n%s", err, strings.Join(said, "\n"), b)
	}
	t.Logf("built and started in %s; the room was told:\n%s", time.Since(began).Round(time.Second), strings.Join(said, "\n"))

	// Nothing can be downloaded now, so whatever works was there already.
	allowed = nil
	if err := h.repo.pack(ctx, filepath.Join(cfg.Dir, "codekai.bundle"), "main"); err != nil {
		t.Fatal(err)
	}
	check := `curl -sf "$ORCHYD/code.bundle" -o /tmp/c && git clone -q -b main /tmp/c ~/c && cd ~/c
		(cd web && npm ci --offline --no-audit --no-fund) && go run . && (cd rs && cargo run -q --offline && cargo clippy -q --offline && cargo fmt) && hello
		python3 -m venv ~/v && ~/v/bin/pip install -q --no-index six 2>/dev/null || ls ~/.cache/pip >/dev/null && echo pip has a cache; ls ~`
	if mine {
		check = `curl -sf "$ORCHYD/code.bundle" -o /tmp/c && git clone -q -b main /tmp/c ~/c && cd ~/c && set -ex; gitleaks version; time go build ./...; (cd web && time npm ci --offline --no-audit --no-fund); (cd tui && time cargo check -q --offline); go test ./internal/crew ./internal/room ./internal/server; df -h / | tail -1`
	}
	out, code, err := h.exec(ctx, "", check, 10*time.Minute)
	t.Logf("%d %v\n%s", code, err, out)
	if err != nil || code != 0 {
		t.Error("something wasn't installed")
	}
	if !mine && (!strings.Contains(out, "Hello, world") || !strings.Contains(out, "\n7\n") || len(said) != 2 || !strings.Contains(said[1], "no such luck")) {
		t.Error("the image isn't what was asked for, or the room wasn't told what is missing")
	}

	// The next goal's machine is a clone of the same image.
	allowed = Registries
	if err := h.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	began = time.Now()
	if err := h.Warm(ctx, "T-2"); err != nil {
		t.Fatal(err)
	}
	t.Logf("the next goal's, in %s", time.Since(began).Round(100*time.Millisecond))
	if len(said) != 2 {
		t.Errorf("it was built again: %q", said[2:])
	}
}
