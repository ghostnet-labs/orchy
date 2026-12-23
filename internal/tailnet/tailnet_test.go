package tailnet

import "testing"

func TestWhatADeviceRuns(t *testing.T) {
	status := []byte(`{"Self":{"OS":"macOS","TailscaleIPs":["100.64.0.1"]},"Peer":{"a":{"OS":"iOS","TailscaleIPs":["100.64.0.7","fd7a::7"]},"b":{"OS":"","TailscaleIPs":["100.64.0.8"]},"c":{"OS":"linux"}}}`)
	for ip, want := range map[string]string{"100.64.0.7": "iOS", "fd7a::7": "iOS", "100.64.0.1": "macOS", "100.64.0.8": "", "100.64.0.9": "", "": ""} {
		if got, err := osOf(status, ip); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, not %q", ip, got, err, want)
		}
	}
}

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
