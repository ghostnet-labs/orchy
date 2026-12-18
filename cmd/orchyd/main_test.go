package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Two orchyds on the same rooms would run, and pay for, every agent twice.
func TestOnlyOneOrchydRunsARoom(t *testing.T) {
	if dir := os.Getenv("LOCK"); dir != "" { // the second one
		if err := lock(dir); err != nil {
			os.Stdout.WriteString(err.Error())
		}
		return
	}
	dir := t.TempDir()
	if err := lock(dir); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(os.Args[0], "-test.run", "^TestOnlyOneOrchydRunsARoom$")
	c.Env = append(os.Environ(), "LOCK="+dir)
	if out, err := c.CombinedOutput(); err != nil || !strings.Contains(string(out), "another orchyd is already running") {
		t.Errorf("the second one started: %v %s", err, out)
	}
}
