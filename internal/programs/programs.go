// Package programs is orchy as it is installed on a Mac: the programs and the
// app, put in place together and packed up for the person's other Macs.
package programs

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Names are what goes in the programs' folder. A folder they are gathered in
// has the app beside them, as "app".
var Names = []string{"orchyd", "orchy", "orchy-tui"}

// Place moves what was gathered in a folder to where it runs from. One that
// isn't there stays as it was. The folder is best on the same disk.
func Place(from, bin, app string) error {
	for _, name := range Names {
		if err := os.Rename(filepath.Join(from, name), filepath.Join(bin, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	fresh := filepath.Join(from, "app")
	if _, err := os.Stat(fresh); err != nil {
		return nil
	}
	if err := os.RemoveAll(app); err != nil {
		return err
	}
	return os.Rename(fresh, app)
}

// Version tells one build of orchyd from another.
func Version(orchyd string) (string, error) {
	f, err := os.Open(orchyd)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Release starts an orchyd only to ask which release it is.
func Release(ctx context.Context, orchyd string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, orchyd, "-version").Output()
	return strings.TrimSpace(string(out)), err
}

// Gather copies what is installed to a folder, for Place to put back.
func Gather(to, bin, app string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, name := range Names {
		b, err := os.ReadFile(filepath.Join(bin, name))
		if os.IsNotExist(err) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(to, name), b, 0o755)
		}
		if err != nil {
			return err
		}
	}
	if _, err := os.Stat(app); err != nil {
		return nil
	}
	return os.CopyFS(filepath.Join(to, "app"), os.DirFS(app))
}

// Pack writes the installed programs and app as a .tar.gz.
func Pack(w io.Writer, bin, app string) error {
	z := gzip.NewWriter(w)
	t := tar.NewWriter(z)
	add := func(path, name string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if err := t.WriteHeader(&tar.Header{Name: name, Mode: int64(info.Mode().Perm()), Size: info.Size(), ModTime: info.ModTime()}); err != nil {
			return err
		}
		_, err = io.Copy(t, f)
		return err
	}
	for _, name := range Names {
		if err := add(filepath.Join(bin, name), name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	err := filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(app, path)
		if err != nil {
			return err
		}
		return add(path, filepath.ToSlash(filepath.Join("app", rel)))
	})
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return errors.Join(t.Close(), z.Close())
}

// Unpack gathers what Pack wrote in a folder, and nothing outside it.
func Unpack(r io.Reader, to string) error {
	z, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || !filepath.IsLocal(h.Name) || !(slices.Contains(Names, h.Name) || strings.HasPrefix(h.Name, "app/")) {
			return fmt.Errorf("%q isn't part of orchy", h.Name)
		}
		path := filepath.Join(to, h.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fs.FileMode(h.Mode).Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, t); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
}
