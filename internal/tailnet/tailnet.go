// Package tailnet is this Mac on the person's own Tailscale network.
package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// ErrMissing is for a Mac without Tailscale.
var ErrMissing = errors.New("Tailscale isn't installed. Install it with: brew install --cask tailscale-app")

// Command finds Tailscale's: on PATH, or inside the Mac app.
func Command() (string, error) {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p, nil
	}
	const app = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
	if _, err := os.Stat(app); err != nil {
		return "", ErrMissing
	}
	return app, nil
}

// Me is this Mac there.
type Me struct {
	Host  string   // its name on the network
	Login string   // whose it is
	Macs  []string // the names of their other Macs that are on
}

// Look asks Tailscale about this Mac.
func Look(ctx context.Context) (*Me, error) {
	ts, err := Command()
	if err != nil {
		return nil, err
	}
	status, err := exec.CommandContext(ctx, ts, "status", "--json").Output()
	if err != nil {
		return nil, errors.New("Tailscale doesn't answer. Open it, sign in, then try again")
	}
	return Parse(status)
}

// OS is what the device at an address on the network runs: "iOS", "macOS".
func OS(ctx context.Context, ip string) (string, error) {
	ts, err := Command()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, err := exec.CommandContext(ctx, ts, "status", "--json").Output()
	if err != nil {
		return "", errors.New("Tailscale doesn't answer")
	}
	return osOf(status, ip)
}

func osOf(status []byte, ip string) (string, error) {
	type node struct {
		OS           string
		TailscaleIPs []string
	}
	var x struct {
		Self node
		Peer map[string]node
	}
	if err := json.Unmarshal(status, &x); err != nil {
		return "", fmt.Errorf("Tailscale's status can't be read: %w", err)
	}
	for _, n := range x.Peer {
		if slices.Contains(n.TailscaleIPs, ip) && n.OS != "" {
			return n.OS, nil
		}
	}
	if slices.Contains(x.Self.TailscaleIPs, ip) && x.Self.OS != "" {
		return x.Self.OS, nil
	}
	return "", errors.New("Tailscale doesn't know the device")
}

// Parse reads Tailscale's own status.
func Parse(status []byte) (*Me, error) {
	type node struct {
		DNSName string
		OS      string
		Online  bool
		UserID  int64
	}
	var x struct {
		BackendState string
		Self         node
		Peer         map[string]node
		User         map[string]struct{ LoginName string }
	}
	if err := json.Unmarshal(status, &x); err != nil {
		return nil, fmt.Errorf("Tailscale's status can't be read: %w", err)
	}
	if x.BackendState != "Running" {
		return nil, errors.New("Tailscale isn't connected. Open it, sign in, then try again")
	}
	me := &Me{Host: strings.TrimSuffix(x.Self.DNSName, "."), Login: x.User[fmt.Sprint(x.Self.UserID)].LoginName}
	if me.Host == "" || me.Login == "" || me.Login == "tagged-devices" {
		return nil, errors.New("Tailscale doesn't say what this Mac is called, or whose it is. Turn on MagicDNS in its admin console, and sign in as yourself")
	}
	for _, p := range x.Peer {
		if p.OS == "macOS" && p.Online && p.UserID == x.Self.UserID {
			me.Macs = append(me.Macs, strings.TrimSuffix(p.DNSName, "."))
		}
	}
	return me, nil
}
