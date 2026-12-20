package tailnet

import "testing"

func TestWhoTailscaleSaysThisIs(t *testing.T) {
	me, err := Parse([]byte(`{"BackendState":"Running","Self":{"DNSName":"studio.tail1.ts.net.","UserID":42},"User":{"42":{"LoginName":"pat@example.com"},"7":{"LoginName":"eve@example.com"}},
		"Peer":{"a":{"DNSName":"air.tail1.ts.net.","OS":"macOS","Online":true,"UserID":42},"b":{"DNSName":"off.tail1.ts.net.","OS":"macOS","UserID":42},
			"c":{"DNSName":"eves.tail1.ts.net.","OS":"macOS","Online":true,"UserID":7},"d":{"DNSName":"phone.tail1.ts.net.","OS":"iOS","Online":true,"UserID":42}}}`))
	if err != nil || me.Host != "studio.tail1.ts.net" || me.Login != "pat@example.com" || len(me.Macs) != 1 || me.Macs[0] != "air.tail1.ts.net" {
		t.Errorf("%+v %v", me, err)
	}
	for _, bad := range []string{`{"BackendState":"NeedsLogin"}`, `{"BackendState":"Running","Self":{"DNSName":"","UserID":42}}`,
		`{"BackendState":"Running","Self":{"DNSName":"x.ts.net.","UserID":1},"User":{"1":{"LoginName":"tagged-devices"}}}`, `nonsense`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("took %s", bad)
		}
	}
}
