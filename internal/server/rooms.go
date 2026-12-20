package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// everyRoom is why a room is paused when the person paused them all, so that
// resuming them all leaves alone the ones paused for another reason.
const everyRoom = "every room"

// pauseAll pauses or resumes every room in use.
func (s *Server) pauseAll(ctx context.Context, pause bool) error {
	ids, err := s.RoomIDs()
	if err != nil {
		return err
	}
	for _, id := range ids {
		r, err := s.Room(id)
		if err != nil {
			return err
		}
		sum, err := r.Summarize(ctx)
		if err != nil {
			return err
		}
		ev := &pb.Event{ActorId: Person, Body: &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{Reason: everyRoom}}}
		if !pause {
			ev.Body = &pb.Event_RoomResumed{RoomResumed: &pb.RoomResumed{}}
		}
		if sum.Archived || sum.Paused == pause || (!pause && sum.PausedWhy != everyRoom) {
			continue
		}
		if _, err := r.Append(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}

// archive stops a room's crew and puts the room away; restoring it starts the
// crew where it left off.
func (s *Server) archive(ctx context.Context, r *room.Room) error {
	if _, err := r.Append(ctx, &pb.Event{ActorId: Person, Body: &pb.Event_RoomArchived{RoomArchived: &pb.RoomArchived{}}}); err != nil {
		return err
	}
	if s.OnGone != nil {
		s.OnGone(r.ID)
	}
	return nil
}

func (s *Server) restore(ctx context.Context, r *room.Room) error {
	if _, err := r.Append(ctx, &pb.Event{ActorId: Person, Body: &pb.Event_RoomRestored{RoomRestored: &pb.RoomRestored{}}}); err != nil {
		return err
	}
	if s.OnRoom != nil && !strings.HasPrefix(r.ID, DemoPrefix) {
		s.OnRoom(r)
	}
	return nil
}

// remove deletes a room for good: its record, its work and its VM. One that is
// in use has its crew stopped first, and is left archived if the rest fails.
// What it cost still counts toward the day and the month.
func (s *Server) remove(ctx context.Context, r *room.Room, typed string) error {
	sum, err := r.Summarize(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(typed) != sum.Name {
		return fmt.Errorf("type the room's name, %s, to delete it", sum.Name)
	}
	if !sum.Archived && s.OnGone != nil {
		s.OnGone(r.ID)
	}
	if s.OnDelete != nil {
		if err := s.OnDelete(ctx, r.ID); err != nil {
			if !sum.Archived {
				err = errors.Join(fmt.Errorf("it is only archived: %w", err), s.archive(ctx, r))
			}
			return err
		}
	}
	// Last of what can fail, as trying again would count it twice.
	if !strings.HasPrefix(r.ID, DemoPrefix) {
		if err := s.keepSpend(ctx, r, time.Now()); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rooms, r.ID)
	r.Close()
	path := filepath.Join(s.dataDir, "rooms", r.ID+".sqlite")
	for _, f := range []string{path + "-wal", path + "-shm", path} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func goneDay(t time.Time) string { return "gone:" + t.Format(time.DateOnly) }

// goneMonth is for the month that began then.
func goneMonth(from time.Time, p string) string {
	return "gone:" + from.Format(time.DateOnly) + ":" + p
}

// keepSpend adds what a room has cost lately to the totals kept for deleted
// rooms, beside the limits.
func (s *Server) keepSpend(ctx context.Context, r *room.Room, now time.Time) error {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	today, err := r.Spent(ctx, day)
	if err != nil {
		return err
	}
	s.mu.Lock()
	all, err := s.limits()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	for _, p := range providers {
		from, _ := month(now, int(all[resetDay(p.id)]))
		by, err := r.Spent(ctx, from)
		if err != nil {
			return err
		}
		if by[p.pb] > 0 {
			if err := s.saveLimit(goneMonth(from, p.id), all[goneMonth(from, p.id)]+by[p.pb]); err != nil {
				return err
			}
		}
	}
	sum := all[goneDay(day)]
	for _, micros := range today {
		sum += micros
	}
	return s.saveLimit(goneDay(day), sum)
}

// Elsewhere looks up a room's goal for another room that waits for it: by its
// id, or with none the one the room is on. where is the room's id or name.
func (s *Server) Elsewhere(ctx context.Context, where, goal string) (*pb.QueueItemHeld, pb.GoalState, error) {
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, 0, err
	}
	for _, id := range ids {
		r, err := s.Room(id)
		if err != nil {
			continue
		}
		sum, err := r.Summarize(ctx)
		if err != nil {
			return nil, 0, err
		}
		if !strings.EqualFold(id, where) && !strings.EqualFold(sum.Name, where) {
			continue
		}
		all, active, err := r.Goals(ctx)
		if err != nil {
			return nil, 0, err
		}
		if goal == "" {
			goal = active
		}
		g, ok := all[goal]
		if !ok {
			return nil, 0, fmt.Errorf("the room %s has no goal to wait for", sum.Name)
		}
		return &pb.QueueItemHeld{RoomId: id, RoomName: sum.Name, GoalId: g.ID, GoalTitle: g.Title}, g.State, nil
	}
	return nil, 0, fmt.Errorf("there is no room %q", where)
}
