package room

import (
	"cmp"
	"slices"
	"strings"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// QueueItem is work waiting its turn behind the active goal.
type QueueItem struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Urgent  bool   `json:"urgent,omitempty"`
	After   *After `json:"after,omitempty"` // what it waits for in another room, if anything
	Minutes int32  `json:"-"`               // the Director's estimate, if it made one
	Micros  int64  `json:"-"`
}

// After is another room's goal that has to finish first.
type After struct {
	Room  string `json:"room"`
	Name  string `json:"name"` // the room's
	Goal  string `json:"goal"`
	Title string `json:"title"`
}

// Queue is what waits, in the person's order.
type Queue []*QueueItem

// Find returns the item called id, or nil.
func (q Queue) Find(id string) *QueueItem {
	for _, x := range q {
		if strings.EqualFold(x.ID, id) {
			return x
		}
	}
	return nil
}

// Next is the first item that can start, or nil.
func (q Queue) Next() *QueueItem {
	for _, x := range q {
		if x.After == nil {
			return x
		}
	}
	return nil
}

func (q *Queue) remove(id string) {
	*q = slices.DeleteFunc(*q, func(x *QueueItem) bool { return strings.EqualFold(x.ID, id) })
}

// Apply folds one event in.
func (q *Queue) Apply(ev *pb.Event) {
	switch b := ev.Body.(type) {
	case *pb.Event_QueueItemAdded:
		x := b.QueueItemAdded
		at := len(*q)
		if n := int(x.Position) - 1; n >= 0 && n < at {
			at = n
		}
		*q = slices.Insert(*q, at, &QueueItem{ID: x.ItemId, Text: x.Text, Minutes: x.GetEstimate().GetMinutes(), Micros: x.GetCostEstimate().GetMicros()})
	case *pb.Event_QueueReordered:
		place := map[string]int{}
		for i, id := range b.QueueReordered.ItemIds {
			place[id] = i - len(b.QueueReordered.ItemIds) // one it doesn't name goes after them
		}
		slices.SortStableFunc(*q, func(a, b *QueueItem) int { return cmp.Compare(place[a.ID], place[b.ID]) })
	case *pb.Event_QueueItemEdited:
		if x := q.Find(b.QueueItemEdited.ItemId); x != nil {
			x.Text = b.QueueItemEdited.Text
		}
	case *pb.Event_QueueItemHeld:
		h := b.QueueItemHeld
		if x := q.Find(h.ItemId); x != nil {
			x.After = &After{h.RoomId, h.RoomName, h.GoalId, h.GoalTitle}
		}
	case *pb.Event_QueueItemReleased:
		if x := q.Find(b.QueueItemReleased.ItemId); x != nil {
			x.After = nil
		}
	case *pb.Event_QueueItemCancelled:
		q.remove(b.QueueItemCancelled.ItemId)
	case *pb.Event_QueueItemMarkedUrgent:
		if x := q.Find(b.QueueItemMarkedUrgent.ItemId); x != nil {
			q.remove(x.ID)
			x.Urgent, x.After = true, nil // now means now
			*q = slices.Insert(*q, 0, x)
		}
	case *pb.Event_GoalStarted:
		if id := b.GoalStarted.QueueItemId; id != "" {
			q.remove(id)
		}
	}
}
