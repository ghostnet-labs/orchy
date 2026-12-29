package crew

import (
	"fmt"
	"regexp"
	"strings"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Threads: a message can answer another, and is then in the thread that one
// is in or starts. What an agent says to it goes there too.

// earlier is how much of a thread an agent is shown, newest kept.
const earlier = 8

// line is what was said or done with that id, or nil.
func (s *state) line(id string) *line {
	if id == "" {
		return nil
	}
	for i := len(s.talk) - 1; i >= 0; i-- {
		if s.talk[i].id == id {
			return &s.talk[i]
		}
	}
	return nil
}

// words is it without what it answers, for quoting it.
func (l *line) words() string { return strings.Replace(l.text, l.re, "", 1) }

// answers is the agent an answer to that is for: who said it or, if that isn't
// an agent, the last one to say something in its thread.
func (s *state) answers(to *line) *member {
	who := func(id string) *member {
		if m := s.members[s.root(id)]; m != nil && !m.left && m.cfg.GetRole() != pb.Role_ROLE_PERSON {
			return m
		}
		return nil
	}
	if m := who(to.who); m != nil {
		return m
	}
	for i := len(s.talk) - 1; i >= 0; i-- {
		if l := s.talk[i]; l.in == to.in {
			if m := who(l.who); m != nil {
				return m
			}
		}
	}
	return nil
}

// underThis marks, in the reason for a wake, the message that an answer goes
// under. The reasons outlive orchyd stopping, so the mark does too.
const underThis = "Your answer goes in that thread, under message "

var under = regexp.MustCompile(underThis + `(\w+)`)

// inThread is what someone woken by a message in a thread needs to know of it.
func (s *state) inThread(ev *pb.Event) string {
	m := ev.GetMessagePosted()
	to := s.line(m.GetReplyTo())
	if to == nil {
		return ""
	}
	var before []string
	for i := len(s.talk) - 1; i >= 0 && len(before) < earlier; i-- {
		if l := s.talk[i]; l.in == ev.ThreadId && l.id != ev.Id && l.id != to.id {
			before = append([]string{"  - " + clip(l.words(), 400)}, before...)
		}
	}
	out := "\n  It answers this: " + clip(to.words(), 2000)
	if len(before) > 0 {
		out += "\n  Also in that thread, oldest first:\n" + strings.Join(before, "\n")
	}
	return fmt.Sprintf("%s\n  %s%s.", out, underThis, ev.Id)
}

// answering is the message that what an agent says next goes under, or nil for
// the room itself: only when all it was told is in one thread.
func (s *state) answering(why []string) (to *line) {
	for _, w := range why {
		x := under.FindAllStringSubmatch(w, -1)
		if len(x) == 0 {
			if strings.HasPrefix(w, named("- The person ")) {
				return nil
			}
			continue
		}
		l := s.line(x[len(x)-1][1])
		if l == nil || (to != nil && to.in != l.in) {
			return nil
		}
		to = l
	}
	return to
}
