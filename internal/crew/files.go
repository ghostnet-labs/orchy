package crew

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

// Files the person attached to a message. Pictures and PDFs are shown to
// whoever the message wakes, and for a while after; everything can be read
// again by name, and an Engineer finds the latest in its VM.
const (
	shownFor = 12 // entries of talk a picture stays in sight without being asked for
	picsMost = 4  // shown at once
	inVM     = 10 // of the latest files, put where an Engineer can open them
)

// withFiles is a message's text, and what came with it by name.
func withFiles(m *pb.MessagePosted) string {
	if len(m.Attachments) == 0 {
		return m.Text
	}
	var names []string
	for _, f := range m.Attachments {
		names = append(names, f.Name)
	}
	return strings.TrimSpace(fmt.Sprintf("%s [attached: %s]", m.Text, strings.Join(names, ", ")))
}

// pictures are the latest ones the person sent, if that was not long ago.
func (c *Crew) pictures(ctx context.Context, s *state) (out []model.File) {
	var since int64
	if n := len(s.talk) - shownFor; n > 0 {
		since = s.talk[n].seq
	}
	for i := len(s.files) - 1; i >= 0 && len(out) < picsMost && s.files[i].seq >= since; i-- {
		if f := s.files[i]; model.Shows(f.Type) {
			if _, data, err := c.room.File(ctx, f.Id); err == nil {
				out = append([]model.File{{Name: f.Name, Type: f.Type, Data: data}}, out...)
			}
		}
	}
	return out
}

// asked hands over what a run asked to see since its last model call.
func (c *Crew) asked(run string) (out []model.File) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	if l := c.live[run]; l != nil {
		out, l.look = l.look, nil
	}
	return out
}

func readAttachment(c *call) (string, error) {
	var found *sent
	for i := range c.s.files { // the latest of that name
		if strings.EqualFold(c.s.files[i].Name, strings.TrimSpace(c.in.Item)) {
			found = &c.s.files[i]
		}
	}
	if found == nil {
		return "", fmt.Errorf("the person attached no file named %q", c.in.Item)
	}
	_, data, err := c.c.room.File(c.ctx, found.Id)
	if err != nil {
		return "", err
	}
	if model.Shows(found.Type) {
		c.c.liveMu.Lock()
		defer c.c.liveMu.Unlock()
		l := c.c.live[c.run]
		if l == nil || l.task != "" {
			return "", errors.New("open it from ~/attachments with Read")
		}
		l.look = append(l.look, model.File{Name: found.Name, Type: found.Type, Data: data})
		return "Here it is.", nil
	}
	if !strings.HasPrefix(found.Type, "text/") {
		return "", fmt.Errorf("%s isn't text, a picture or a PDF, so it can't be read here", found.Name)
	}
	return clip(string(data), 60_000), nil
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// forVM are the latest files, for an Engineer's machine, and what its
// assignment says of them.
func (c *Crew) forVM(ctx context.Context, s *state) (out []hands.File, about string) {
	var b strings.Builder
	taken := map[string]bool{}
	for _, f := range s.files[max(0, len(s.files)-inVM):] {
		_, data, err := c.room.File(ctx, f.Id)
		if err != nil {
			continue
		}
		name := strings.TrimLeft(unsafe.ReplaceAllString(f.Name, "-"), ".-")
		if name == "" || taken[strings.ToLower(name)] {
			name = strings.ToLower(f.Id[len(f.Id)-6:]) + "-" + name
		}
		taken[strings.ToLower(name)] = true
		out = append(out, hands.File{Name: name, Data: data})
		fmt.Fprintf(&b, "- ~/attachments/%s", name)
		if f.with != "" {
			fmt.Fprintf(&b, ", sent with: %s", clip(strings.ReplaceAll(f.with, "\n", " "), 200))
		}
		b.WriteString("\n")
	}
	if len(out) > 0 {
		about = "\n## Files the person sent to the room\nOpen the ones that matter to your task with Read, which also shows pictures and PDFs. They aren't part of the repository.\n" + b.String()
	}
	return out, about
}
