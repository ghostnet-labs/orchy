package keys

import (
	"strings"
	"testing"
)

func TestOnlyAKeyIsSent(t *testing.T) {
	const password = "hunter2 my mac"
	for provider, key := range map[string]string{"anthropic": "sk-ant-x", "openai": "sk-x", Admin: "sk-ant-admin01-x"} {
		if err := check(provider, key); err != nil {
			t.Errorf("%s: %v", provider, err)
		}
		if err := check(provider, password); err == nil || strings.Contains(err.Error(), password) {
			t.Errorf("%s took a password, or repeated it: %v", provider, err)
		}
	}
	if check(Admin, "sk-ant-api03-x") == nil {
		t.Error("an ordinary key passed for an admin key")
	}
}
