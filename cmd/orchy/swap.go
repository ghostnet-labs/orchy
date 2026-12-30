package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/release"
)

// swap puts a release that orchyd fetched in the place of this one, and puts
// this one back if that doesn't hold. orchyd starts it, in the version that
// runs until then, and is stopped by it.
func (s *setup) swap(from, tag string) error {
	dir := filepath.Dir(from)
	before := filepath.Join(dir, "previous")
	if err := os.RemoveAll(before); err != nil {
		return err
	}
	if err := programs.Gather(before, s.bin, s.app); err != nil {
		return err
	}
	if err := release.Note(dir, release.Last{Tag: tag, State: release.Trying}); err != nil {
		return err
	}
	end, _ := os.Stat(s.log)
	put := func(what string) error {
		if err := s.stop(); err != nil {
			return err
		}
		if err := programs.Place(what, s.bin, s.app); err != nil {
			return err
		}
		return s.start()
	}
	err := put(from)
	if err == nil {
		err = s.holds()
	}
	if err == nil {
		return release.Note(dir, release.Last{Tag: tag, State: release.Held})
	}
	why := s.lastWords(end)
	if why == "" {
		why = "it didn't answer"
	}
	return errors.Join(put(before), release.Note(dir, release.Last{Tag: tag, State: release.Back, Why: why}))
}

// holds watches an orchyd that has just started.
func (s *setup) holds() error {
	watch := s.watch
	if watch == 0 {
		watch = time.Minute
	}
	_, first, _ := s.loaded()
	missed := 0
	for end := time.Now().Add(watch); time.Now().Before(end); time.Sleep(time.Second) {
		if _, now, _ := s.loaded(); now != first || now == "" {
			return errors.New("it stopped")
		}
		if _, err := s.rooms(); err == nil {
			missed = 0
		} else if missed++; missed > 5 {
			return fmt.Errorf("it stopped answering: %w", err)
		}
	}
	return nil
}

// lastWords is the last line that was printed since the log was as it is given.
func (s *setup) lastWords(since os.FileInfo) string {
	b, err := os.ReadFile(s.log)
	if err != nil {
		return ""
	}
	if since != nil && int64(len(b)) >= since.Size() {
		b = b[since.Size():]
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	last := []rune(lines[len(lines)-1])
	return string(last[:min(len(last), 200)])
}
