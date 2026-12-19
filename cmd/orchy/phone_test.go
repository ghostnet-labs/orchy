package main

import "testing"

func TestWhoTailscaleSaysThisIs(t *testing.T) {
	host, login, err := network([]byte(`{"BackendState":"Running","Self":{"DNSName":"studio.tail1.ts.net.","UserID":42},"User":{"42":{"LoginName":"pat@example.com"},"7":{"LoginName":"eve@example.com"}}}`))
	if err != nil || host != "studio.tail1.ts.net" || login != "pat@example.com" {
		t.Errorf("%q %q %v", host, login, err)
	}
	for _, bad := range []string{`{"BackendState":"NeedsLogin"}`, `{"BackendState":"Running","Self":{"DNSName":"","UserID":42}}`,
		`{"BackendState":"Running","Self":{"DNSName":"x.ts.net.","UserID":1},"User":{"1":{"LoginName":"tagged-devices"}}}`, `nonsense`} {
		if _, _, err := network([]byte(bad)); err == nil {
			t.Errorf("took %s", bad)
		}
	}
}
