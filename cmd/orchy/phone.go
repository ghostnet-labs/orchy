package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"

	"github.com/ghostnet-labs/orchy/internal/tailnet"
)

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
	ts, err := tailnet.Command()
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
	me, err := tailnet.Look(context.Background())
	if err != nil {
		return err
	}
	host, login := me.Host, me.Login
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
