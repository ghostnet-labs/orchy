package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ghostnet-labs/orchy/internal/backup"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// One Mac runs the rooms. They go to another in two ways: the new one asks the
// old for them, or, if the old one is gone, gets the backup another of the
// person's Macs kept. Either way the old one stops, at once or when it is next
// on, so that no room is ever worked on two Macs.

// Moved is kept, in moved.json, on a Mac whose rooms went to another.
type Moved struct {
	Mac     string `json:"mac"`     // what that one is called
	Address string `json:"address"` // where it is, once it can be reached
}

// takeover is kept, in takeover.json, until the Mac the rooms came from knows.
type takeover struct {
	Host    string `json:"host"`
	Address string `json:"address"`
	Told    string `json:"told"` // the address of ours it was told
}

func (s *Server) file(name string) string { return filepath.Join(s.dataDir, name) }

func readJSON(path string, into any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, into) == nil
}

func writeFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadMoved is where a data folder's rooms went, or nil.
func ReadMoved(dataDir string) *Moved {
	m := &Moved{}
	if !readJSON(filepath.Join(dataDir, "moved.json"), m) {
		return nil
	}
	return m
}

// hostID tells this orchyd's data from another's. A restored one gets its own.
func (s *Server) hostID() (string, error) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	var x struct{ ID string }
	if readJSON(s.file("host.json"), &x) && x.ID != "" {
		return x.ID, nil
	}
	x.ID = ulid.Make().String()
	return x.ID, writeFile(s.file("host.json"), x)
}

// thisMac is what the person calls this Mac.
func thisMac() string {
	if out, err := exec.Command("scutil", "--get", "ComputerName").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	name, _ := os.Hostname()
	return name
}

// Host is what one Mac of the person's tells another about itself.
type Host struct {
	ID    string   `json:"id"`
	Mac   string   `json:"mac"`
	Rooms []string `json:"rooms"`
}

// real are the rooms people's crews work in, open.
func (s *Server) real() (out []*room.Room, err error) {
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if strings.HasPrefix(id, DemoPrefix) {
			continue
		}
		r, err := s.Room(id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) host(ctx context.Context) (h Host, err error) {
	if h.ID, err = s.hostID(); err != nil {
		return h, err
	}
	h.Mac, h.Rooms = thisMac(), []string{}
	rooms, err := s.real()
	if err != nil {
		return h, err
	}
	for _, r := range rooms {
		sum, err := r.Summarize(ctx)
		if err != nil {
			return h, err
		}
		h.Rooms = append(h.Rooms, sum.Name)
	}
	return h, nil
}

// writeBackup packs everything as it is now.
func (s *Server) writeBackup(ctx context.Context, w io.Writer) error {
	rooms, err := s.real()
	if err != nil {
		return err
	}
	id, err := s.hostID()
	if err != nil {
		return err
	}
	p, err := s.phone()
	if err != nil {
		return err
	}
	m := backup.Manifest{Host: id, Mac: thisMac()}
	if p.Host != "" {
		m.Address = "https://" + p.Host
	}
	return backup.Write(ctx, w, s.dataDir, rooms, m)
}

// stamp changes whenever there is something new to back up.
func (s *Server) stamp() (string, error) {
	rooms, err := s.real()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, r := range rooms {
		fmt.Fprintln(h, r.ID, r.LastSeq())
	}
	for _, name := range []string{"limits.json", "theme.json"} {
		b, _ := os.ReadFile(s.file(name))
		fmt.Fprintln(h, name, string(b))
	}
	return `"` + hex.EncodeToString(h.Sum(nil))[:32] + `"`, nil
}

// handOver stops the crews, for another Mac to have the rooms. If it doesn't
// take them after all, orchyd starts again as it was.
func (s *Server) handOver() {
	s.hostMu.Lock()
	first := s.handing == nil
	if first {
		s.handing = time.AfterFunc(handFor, func() {
			log.Print("the rooms weren't taken over, so they carry on here")
			s.again()
		})
	}
	s.hostMu.Unlock()
	if first && s.OnStop != nil {
		s.OnStop()
	}
}

// handFor is how long another Mac has to take the rooms once it asked.
const handFor = 10 * time.Minute

// again has orchyd start afresh; launchd does the starting.
func (s *Server) again() {
	if s.Restart != nil {
		s.Restart()
	}
}

// leave has this Mac give its rooms up to another, for good.
func (s *Server) leave(to Moved) error {
	if to.Address != "" && !strings.HasPrefix(to.Address, "https://") {
		return errors.New("that isn't an address orchy can follow")
	}
	if err := writeFile(s.file("moved.json"), to); err != nil {
		return err
	}
	if to.Address != "" {
		if err := os.WriteFile(s.file("home"), []byte(to.Address+"\n"), 0o600); err != nil {
			return err
		}
	}
	s.handOver()
	s.tellMacs(Followed{State: &State{Moved: to.Address, Waiting: []Notice{}}})
	log.Printf("the rooms went to %s", to.Mac)
	time.AfterFunc(time.Second, s.again) // once this answer and the Macs' news are out
	return nil
}

// restored finishes putting rooms here: this is a host of its own from now on.
func (s *Server) restored(m backup.Manifest) error {
	os.Remove(s.file("host.json"))
	if err := writeFile(s.file("repos.json"), m.Repos); err != nil {
		return err
	}
	return writeFile(s.file("takeover.json"), takeover{Host: m.Host, Address: m.Address})
}

// TellOld has the Mac the rooms came from stop, however long it takes until it
// is on, and follow this one once there is an address for it.
func (s *Server) TellOld(ctx context.Context) {
	for wait := time.Duration(0); ; wait = time.Minute {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		var t takeover
		if !readJSON(s.file("takeover.json"), &t) || t.Address == "" {
			continue
		}
		p, err := s.phone()
		if err != nil {
			continue
		}
		ours := ""
		if p.Host != "" {
			ours = "https://" + p.Host
		}
		if t.Told != "" && t.Told == ours || t.Told == "stopped" && ours == "" {
			continue
		}
		body, _ := json.Marshal(map[string]string{"host": t.Host, "mac": thisMac(), "address": ours})
		if _, err := s.askMac(ctx, t.Address+"/api/moved", string(body), nil); err != nil {
			continue
		}
		if t.Told = ours; ours == "" {
			t.Told = "stopped"
		}
		if err := writeFile(s.file("takeover.json"), t); err != nil {
			log.Print(err)
		}
	}
}

// askMac sends another of the person's Macs a request. With take, the answer's
// body goes there; without, only whether it went well counts.
func (s *Server) askMac(ctx context.Context, address, body string, take func(io.Reader) error) (string, error) {
	if take == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	c := s.macClient
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", errors.New("that Mac can't be reached; is it awake, and Tailscale on?")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return "", errors.New(strings.TrimSpace(string(msg)))
	}
	if take != nil {
		return "", take(resp.Body)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(b), err
}

// bring moves the rooms of the orchyd at an address here.
func (s *Server) bring(ctx context.Context, address string) error {
	if err := s.empty(); err != nil {
		return err
	}
	var m backup.Manifest
	if _, err := s.askMac(ctx, address+"/api/handover", "{}", func(r io.Reader) (err error) {
		m, err = backup.Restore(ctx, r, s.dataDir)
		return err
	}); err != nil {
		return err
	}
	m.Address = address
	if err := s.restored(m); err != nil {
		return err
	}
	p, err := s.phone()
	if err != nil {
		return err
	}
	t := takeover{Host: m.Host, Address: address, Told: "stopped"}
	told := map[string]string{"host": m.Host, "mac": thisMac()}
	if p.Host != "" {
		t.Told = "https://" + p.Host
		told["address"] = t.Told
	}
	body, _ := json.Marshal(told)
	if _, err := s.askMac(ctx, address+"/api/moved", string(body), nil); err != nil {
		log.Printf("the Mac the rooms came from isn't told yet: %v", err) // TellOld goes on trying
		return nil
	}
	return writeFile(s.file("takeover.json"), t)
}

// MacHeader is where a Mac that keeps copies says what it is called, and
// VersionHeader which orchyd it runs.
const (
	MacHeader     = "Orchy-Mac"
	VersionHeader = "Orchy-Version"
)

// keptBy notes that a Mac has a copy of everything up to now, and its version.
func (s *Server) keptBy(mac, version string) error {
	if mac == "" || len(mac) > 100 {
		return nil
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	all := map[string]time.Time{}
	readJSON(s.file("copies.json"), &all)
	all[mac] = time.Now().UTC()
	if err := writeFile(s.file("copies.json"), all); err != nil {
		return err
	}
	runs := map[string]string{}
	readJSON(s.file("versions.json"), &runs)
	if len(version) > 100 || runs[mac] == version {
		return nil
	}
	runs[mac] = version
	return writeFile(s.file("versions.json"), runs)
}

// current are the Macs that run the same orchy as this one; nil if this one has
// none to give them. One that has never said which it runs is older than that.
func (s *Server) current() []string {
	mine := ""
	if s.Programs != "" {
		mine = s.version()
	}
	if mine == "" {
		return nil
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	runs, out := map[string]string{}, []string{}
	readJSON(s.file("versions.json"), &runs)
	for mac, v := range runs {
		if v == mine {
			out = append(out, mac)
		}
	}
	return out
}

// copies are the Macs that have one, and when each last made sure.
func (s *Server) copies() map[string]time.Time {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	all := map[string]time.Time{}
	readJSON(s.file("copies.json"), &all)
	return all
}

// ThisMac is what the person calls this Mac.
func ThisMac() string { return thisMac() }

// empty refuses to put rooms where there are some.
func (s *Server) empty() error {
	rooms, err := s.real()
	if err == nil && len(rooms) > 0 {
		err = errors.New("this Mac has rooms already")
	}
	return err
}

func (s *Server) hostRoutes(mux *http.ServeMux, post func(path, where string, do func(r *http.Request, body []byte) (any, error))) {
	mux.HandleFunc("GET /api/host", func(w http.ResponseWriter, r *http.Request) {
		h, err := s.host(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, h)
	})
	send := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		if err := s.writeBackup(r.Context(), w); err != nil {
			log.Printf("the rooms weren't sent: %v", err)
			panic(http.ErrAbortHandler) // so that it doesn't look complete
		}
	}
	mux.HandleFunc("GET /api/backup", func(w http.ResponseWriter, r *http.Request) {
		now, err := s.stamp()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", now)
		if r.Header.Get("If-None-Match") == now {
			w.WriteHeader(http.StatusNotModified)
		} else {
			send(w, r)
		}
		if err := s.keptBy(r.Header.Get(MacHeader), r.Header.Get(VersionHeader)); err != nil {
			log.Print(err)
		}
	})
	mux.HandleFunc("POST /api/handover", func(w http.ResponseWriter, r *http.Request) {
		s.handOver()
		send(w, r)
	})
	post("/api/moved", "both", func(_ *http.Request, body []byte) (any, error) {
		var x struct{ Host, Mac, Address string }
		if err := json.Unmarshal(body, &x); err != nil {
			return nil, err
		}
		if id, err := s.hostID(); err != nil || id != x.Host {
			return nil, errors.Join(errors.New("those rooms aren't from this Mac"), err)
		}
		return true, s.leave(Moved{Mac: x.Mac, Address: x.Address})
	})
	post("/api/moved/back", "mac", func(*http.Request, []byte) (any, error) {
		for _, name := range []string{"moved.json", "home"} {
			if err := os.Remove(s.file(name)); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
		os.Remove(s.file("host.json")) // the other Mac won't stop it again
		time.AfterFunc(time.Second, s.again)
		return true, nil
	})
	mux.HandleFunc("POST /api/restore", func(w http.ResponseWriter, r *http.Request) {
		err := s.empty()
		var m backup.Manifest
		if err == nil {
			m, err = backup.Restore(r.Context(), http.MaxBytesReader(w, r.Body, 8<<30), s.dataDir)
		}
		if err == nil {
			err = s.restored(m)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, m)
		time.AfterFunc(time.Second, s.again)
	})
}
