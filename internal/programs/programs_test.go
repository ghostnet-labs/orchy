package programs

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestWhatIsPackedOnOneMacIsPutInPlaceOnAnother(t *testing.T) {
	here, there := t.TempDir(), t.TempDir()
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(here+"/bin/orchyd", "new", 0o755)
	write(here+"/bin/orchy", "cli", 0o755)
	write(here+"/bin/secret", "not orchy's", 0o600)
	write(here+"/Orchy.app/Contents/MacOS/orchy-notify", "app", 0o755)
	write(there+"/bin/orchyd", "old", 0o755)
	write(there+"/Orchy.app/Contents/stale", "x", 0o644)

	var b bytes.Buffer
	if err := Pack(&b, here+"/bin", here+"/Orchy.app"); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(&b, there+"/fresh"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(there + "/fresh/secret"); err == nil {
		t.Error("it packed something else from the folder")
	}
	if err := Place(there+"/fresh", there+"/bin", there+"/Orchy.app"); err != nil {
		t.Fatal(err)
	}
	a, _ := Version(here + "/bin/orchyd")
	if b, err := Version(there + "/bin/orchyd"); err != nil || a != b {
		t.Errorf("%s isn't %s: %v", b, a, err)
	}
	if info, err := os.Stat(there + "/Orchy.app/Contents/MacOS/orchy-notify"); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the app: %v %v", info, err)
	}
	if _, err := os.Stat(there + "/Orchy.app/Contents/stale"); err == nil {
		t.Error("the old app is mixed in")
	}
}

func TestUnpackStaysInItsFolder(t *testing.T) {
	for _, name := range []string{"../orchyd", "/tmp/orchyd", "app/../../x", "other"} {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		w := tar.NewWriter(z)
		w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: 1})
		w.Write([]byte("x"))
		w.Close()
		z.Close()
		if err := Unpack(&b, t.TempDir()); err == nil {
			t.Errorf("%s was unpacked", name)
		}
	}
}
