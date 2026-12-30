package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/ghostnet-labs/orchy/internal/programs"
)

// pack builds orchy from its checkout into the one file a release has, with no
// trace of where that checkout is.
func (s *setup) pack(path, tag string) error {
	dir, err := os.MkdirTemp("", "orchy-pack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	s.release = tag
	if err := s.fromCheckout(dir); err != nil {
		return err
	}
	for _, name := range append([]string{"app"}, programs.Names...) {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return errors.New("a release needs all of it, and " + name + " wasn't built")
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(programs.Pack(f, dir, filepath.Join(dir, "app")), f.Close())
}
