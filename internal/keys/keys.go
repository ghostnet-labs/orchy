// Package keys reads orchy's provider keys from the macOS Keychain. They are
// never logged, stored anywhere else, or sent to a VM.
package keys

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// Admin is the name of the Anthropic key that reads what the whole account has
// cost. It can't call a model. It can manage the account, so it is only used to
// read, and only in internal/server/account.go.
const Admin = "anthropic-admin"

// starts is how each provider's keys begin.
var starts = map[string]string{"anthropic": "sk-ant-", "openai": "sk-", Admin: "sk-ant-admin"}

// Add is the command that stores or replaces a provider's key; the person runs
// it. It asks for "password data", which is easy to take for the Mac's own.
func Add(provider string) string {
	return fmt.Sprintf("security add-generic-password -U -s orchy-%s -a orchy -w", provider)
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
	if err := check(provider, key); err != nil {
		return "", err
	}
	return key, nil
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Check says what is wrong with something offered as a provider's key, if
// anything is.
func Check(provider, key string) error {
	if _, ok := starts[provider]; !ok {
		return fmt.Errorf("orchy has no use for a key of %q", provider)
	}
	if !strings.HasPrefix(key, starts[provider]) || !plain.MatchString(key) {
		return fmt.Errorf("that isn't the right kind of key: it starts with %s", starts[provider])
	}
	return nil
}

// Set stores a provider's key, in place of any there was. It goes to the
// Keychain's own tool on its input, so that it never shows in a process list.
func Set(provider, key string) error {
	if err := Check(provider, key); err != nil {
		return err
	}
	c := exec.Command("security", "-i")
	c.Stdin = strings.NewReader("add-generic-password -U -s orchy-" + provider + " -a orchy -w " + key + "\n")
	out, err := c.CombinedOutput()
	if got, gerr := Get(provider); err != nil || gerr != nil || got != key {
		return errors.New("the Keychain didn't take it: " + strings.TrimSpace(strings.ReplaceAll(string(out), key, "…")))
	}
	return nil
}

// check keeps anything that isn't a key, such as the Mac's password, from being
// sent to a provider.
func check(provider, key string) error {
	if !strings.HasPrefix(key, starts[provider]) {
		return fmt.Errorf("what's in the Keychain as orchy-%s isn't that kind of key, which starts with %s, so orchy didn't send it. Run `%s` in Terminal to replace it", provider, starts[provider], Add(provider))
	}
	return nil
}
