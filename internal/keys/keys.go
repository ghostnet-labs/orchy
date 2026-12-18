// Package keys reads orchy's provider keys from the macOS Keychain. They are
// never logged, stored anywhere else, or sent to a VM.
package keys

import (
	"fmt"
	"os/exec"
	"strings"
)

// Add is the command that stores a provider's key; the person runs it.
func Add(provider string) string {
	return fmt.Sprintf("security add-generic-password -s orchy-%s -a orchy -w", provider)
}

// Present reports whether a provider's key exists, without reading it.
func Present(provider string) bool {
	return exec.Command("security", "find-generic-password", "-s", "orchy-"+provider, "-a", "orchy").Run() == nil
}

// Get reads a provider's key.
func Get(provider string) (string, error) {
	out, err := exec.Command("security", "find-generic-password", "-s", "orchy-"+provider, "-a", "orchy", "-w").Output()
	key := strings.TrimSpace(string(out))
	if err != nil || key == "" {
		return "", fmt.Errorf("orchy has no %s key. Add it in Terminal with: %s", provider, Add(provider))
	}
	return key, nil
}
