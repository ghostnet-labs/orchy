package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

// tailscale finds its command: on PATH, or inside the Mac app.
func tailscale() (string, error) {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p, nil
	}
	const app = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
	if _, err := os.Stat(app); err != nil {
		return "", errors.New("Tailscale isn't installed. Install it with: brew install --cask tailscale-app")
	}
	return app, nil
}

// network is this Mac's name on the person's Tailscale network, and their login.
func network(status []byte) (host, login string, err error) {
	var x struct {
		BackendState string
		Self         struct {
			DNSName string
			UserID  int64
		}
		User map[string]struct{ LoginName string }
	}
	if err := json.Unmarshal(status, &x); err != nil {
		return "", "", fmt.Errorf("Tailscale's status can't be read: %w", err)
	}
	if x.BackendState != "Running" {
		return "", "", errors.New("Tailscale isn't connected. Open it, sign in, then try again")
	}
	host, login = strings.TrimSuffix(x.Self.DNSName, "."), x.User[fmt.Sprint(x.Self.UserID)].LoginName
	if host == "" || login == "" || login == "tagged-devices" {
		return "", "", errors.New("Tailscale doesn't say what this Mac is called, or whose it is. Turn on MagicDNS in its admin console, and sign in as yourself")
	}
	return host, login, nil
}

func (s *setup) tell(path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	resp, err := http.Post("http://"+s.addr+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("orchyd doesn't answer at http://%s; see orchy --status", s.addr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return nil
}

// phone lets the person's phone in, or no more.
func (s *setup) phone(what string, in io.Reader) error {
	ts, err := tailscale()
	if err != nil {
		return err
	}
	if what == "off" {
		if err := s.tell("/api/phone/off", nil); err != nil {
			return err
		}
		if out, err := exec.Command(ts, "serve", "--https=443", "off").CombinedOutput(); err != nil {
			return fmt.Errorf("orchy is closed to your phone, but Tailscale still listens for it: %s", strings.TrimSpace(string(out)))
		}
		s.say("Your phone can't reach orchy any more. It is remembered, so orchy phone on brings it back.")
		return nil
	}
	status, err := exec.Command(ts, "status", "--json").Output()
	if err != nil {
		return errors.New("Tailscale doesn't answer. Open it, sign in, then try again")
	}
	host, login, err := network(status)
	if err != nil {
		return err
	}
	s.say("Your phone will reach orchy at https://%s", host)
	s.say("  Only devices signed in to Tailscale as %s get in.", login)
	s.say("  Its certificate goes in a public log, so the name %s is public from then on, for good.", host)
	s.say("  Nobody outside your network can open it. To change the name first, rename this Mac in Tailscale.")
	fmt.Fprint(s.out, "Go ahead? Type yes: ")
	if yes, _ := bufio.NewReader(in).ReadString('\n'); strings.TrimSpace(strings.ToLower(yes)) != "yes" {
		s.say("Nothing was changed.")
		return nil
	}
	// It may print a page on which to allow HTTPS, and wait for that.
	c := exec.Command(ts, "serve", "--bg", "--https=443", "http://"+s.addr)
	c.Stdout, c.Stderr = s.out, s.out
	if err := c.Run(); err != nil {
		return fmt.Errorf("Tailscale couldn't serve orchy: %w", err)
	}
	if err := s.tell("/api/phone/on", map[string]string{"host": host, "login": login}); err != nil {
		return err
	}
	s.say("On. Open https://%s on your phone or another computer. It shows what is left to set up.", host)
	return nil
}
