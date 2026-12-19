package hands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Registries are the package registries a room can allow with one choice.
var Registries = []string{
	"registry.npmjs.org", "pypi.org", "files.pythonhosted.org", "proxy.golang.org", "sum.golang.org",
	"index.crates.io", "static.crates.io", "rubygems.org", "index.rubygems.org",
}

// connect is the one way out of a VM besides the model API: an encrypted
// connection to a host the person allowed for the room. What goes through it
// can't be seen, so a host is allowed by exact name, and only where it is
// public: a name that points back into this Mac or its network goes nowhere.
func (h *Hands) connect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || port != "443" || !h.mayReach(strings.ToLower(host)) {
		http.Error(w, "orchy: this room's VM may not reach "+r.Host, http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	reach := h.cfg.Dial
	if reach == nil {
		reach = (&net.Dialer{Control: publicOnly}).DialContext
	}
	there, err := reach(ctx, "tcp", r.Host)
	if err != nil {
		http.Error(w, "orchy: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer there.Close()
	here, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer here.Close()
	here.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	done := make(chan struct{}, 2)
	go func() { io.Copy(there, buffered); done <- struct{}{} }()
	go func() { io.Copy(here, there); done <- struct{}{} }()
	<-done
}

// mayReach reports whether the person allowed a host for the room.
func (h *Hands) mayReach(host string) bool {
	if !h.cfg.browser {
		return slices.Contains(h.registries(), host)
	}
	return h.cfg.Sites != nil && Within(h.cfg.Sites(), host)
}

// publicOnly refuses an address that isn't on the internet.
func publicOnly(_, address string, _ syscall.RawConn) error {
	a, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if ip := a.Addr().Unmap(); !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		return errors.New("that name points to a private address")
	}
	return nil
}

func (h *Hands) registries() []string {
	if h.cfg.Registries == nil {
		return nil
	}
	return h.cfg.Registries()
}

func (h *Hands) serveRegistries(w http.ResponseWriter, _ *http.Request) {
	list := h.registries()
	if list == nil {
		list = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(list)
}
