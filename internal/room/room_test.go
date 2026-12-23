package room

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

var ctx = context.Background()

func open(t *testing.T) (*Room, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "room.sqlite")
	r, err := Open(path, "room1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, path
}

func joined(id, name string, role pb.Role) *pb.Event {
	return &pb.Event{ActorId: "orchyd", Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{
		MemberId: id, Config: &pb.MemberConfig{Name: name, Role: role, Model: "claude-opus-5-5"}}}}
}

func posted(actor, text string) *pb.Event {
	return &pb.Event{ActorId: actor, ThreadId: "t1", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
		MessageId: "m-" + text, Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: text}}}
}

func mustAppend(t *testing.T, r *Room, evs ...*pb.Event) {
	t.Helper()
	for _, ev := range evs {
		if _, err := r.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
}

// dump renders every view, so a rebuild can be compared with what appends built.
func dump(t *testing.T, r *Room) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT member_id, name, role, COALESCE(parent_id, ''), state, joined_seq, COALESCE(left_seq, 0) FROM members ORDER BY member_id`,
		`SELECT seq, message_id, actor, COALESCE(thread_id, ''), kind, text FROM messages ORDER BY seq`,
	} {
		rows, err := r.db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, vals...)
		}
		rows.Close()
	}
	return b.String()
}

func TestAppendAssignsSeqIDTimeAndType(t *testing.T) {
	r, _ := open(t)
	a, err := r.Append(ctx, joined("kai", "Kai", pb.Role_ROLE_ENGINEER))
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.Append(ctx, posted("kai", "hello"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Seq != 1 || b.Seq != 2 || r.LastSeq() != 2 {
		t.Fatalf("seq: got %d, %d, last %d", a.Seq, b.Seq, r.LastSeq())
	}
	if a.Id == "" || a.Id >= b.Id || a.At == nil || a.RoomId != "room1" {
		t.Fatalf("ids, time or room not set: %v / %v", a, b)
	}
	var typ string
	if err := r.db.QueryRow(`SELECT type FROM events WHERE seq = 1`).Scan(&typ); err != nil || typ != "member.joined" {
		t.Fatalf("type: %q, %v", typ, err)
	}
}

func TestAppendRejectsEventsWithoutBodyOrActor(t *testing.T) {
	r, _ := open(t)
	if _, err := r.Append(ctx, &pb.Event{ActorId: "kai"}); err == nil {
		t.Fatal("appended an event without a body")
	}
	if _, err := r.Append(ctx, posted("", "x")); err == nil {
		t.Fatal("appended an event without an actor")
	}
	if r.LastSeq() != 0 {
		t.Fatalf("a refused event used up a seq: %d", r.LastSeq())
	}
}

func TestLogIsAppendOnly(t *testing.T) {
	r, _ := open(t)
	mustAppend(t, r, posted("you", "hi"))
	if _, err := r.db.Exec(`UPDATE events SET actor = 'x'`); err == nil {
		t.Fatal("an event was updated")
	}
	if _, err := r.db.Exec(`DELETE FROM events`); err == nil {
		t.Fatal("an event was deleted")
	}
}

func TestViewsFollowTheLogAndRebuildIdentically(t *testing.T) {
	r, _ := open(t)
	mustAppend(t, r,
		joined("morgan", "Morgan", pb.Role_ROLE_DIRECTOR),
		joined("kai", "Kai", pb.Role_ROLE_ENGINEER),
		&pb.Event{ActorId: "orchyd", Body: &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{
			MemberId: "kai", State: pb.MemberState_MEMBER_STATE_WORKING}}},
		&pb.Event{ActorId: "you", Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{
			MemberId: "kai", Config: &pb.MemberConfig{Name: "Kai B", Role: pb.Role_ROLE_ENGINEER}}}},
		posted("kai", "on it"),
		&pb.Event{ActorId: "you", Body: &pb.Event_MemberLeft{MemberLeft: &pb.MemberLeft{MemberId: "kai", TasksHandedTo: "morgan"}}},
	)
	want := "kai Kai B 4  3 2 6\nmorgan Morgan 2  1 1 0\n5 m-on it kai t1 1 on it\n"
	if got := dump(t, r); got != want {
		t.Fatalf("views after appends:\n%s\nwant:\n%s", got, want)
	}
	if err := r.RebuildViews(ctx); err != nil {
		t.Fatal(err)
	}
	if got := dump(t, r); got != want {
		t.Fatalf("views after rebuild:\n%s\nwant:\n%s", got, want)
	}
}

func TestSomeoneRemovedCanJoinAgain(t *testing.T) {
	r, _ := open(t)
	mustAppend(t, r,
		joined("kai", "Kai", pb.Role_ROLE_ENGINEER),
		&pb.Event{ActorId: "you", Body: &pb.Event_MemberLeft{MemberLeft: &pb.MemberLeft{MemberId: "kai"}}},
		joined("kai", "Kai", pb.Role_ROLE_REVIEWER),
	)
	if here, err := r.HasMember(ctx, "kai"); err != nil || !here {
		t.Fatalf("kai is here: %v, %v", here, err)
	}
	if _, err := r.Append(ctx, joined("kai", "Kai", pb.Role_ROLE_ENGINEER)); err == nil {
		t.Fatal("someone who is here joined a second time")
	}
}

func TestReopenContinuesTheLog(t *testing.T) {
	r, path := open(t)
	mustAppend(t, r, posted("you", "one"), posted("you", "two"))
	r.Close()
	r2, err := Open(path, "room1")
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	ev, err := r2.Append(ctx, posted("you", "three"))
	if err != nil || ev.Seq != 3 {
		t.Fatalf("after reopen: seq %d, %v", ev.GetSeq(), err)
	}
	evs, err := r2.Since(ctx, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range evs {
		texts = append(texts, e.GetMessagePosted().GetText())
	}
	if strings.Join(texts, ",") != "two,three" {
		t.Fatalf("Since(1): %v", texts)
	}
}

func TestSubscribeHasNoGapBetweenPastAndLive(t *testing.T) {
	r, _ := open(t)
	mustAppend(t, r, posted("you", "one"), posted("you", "two"))
	past, sub, err := r.Subscribe(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Unsubscribe(sub)
	if len(past) != 1 || past[0].Seq != 2 {
		t.Fatalf("past: %v", past)
	}
	mustAppend(t, r, posted("you", "three"))
	if err := r.AppendOutput(ctx, "run1", pb.OutputStream_OUTPUT_STREAM_STDOUT, []byte("ok\n")); err != nil {
		t.Fatal(err)
	}
	if f := <-sub.C; f.GetEvent().GetSeq() != 3 {
		t.Fatalf("live: %v", f)
	}
	select {
	case f := <-sub.C:
		t.Fatalf("got output without asking for it: %v", f)
	default:
	}
}

func TestSubscribingDuringAppendsMissesAndRepeatsNothing(t *testing.T) {
	r, _ := open(t)
	const before, during = 2000, subBuffer // as many as a Sub holds unread
	for range before {
		mustAppend(t, r, posted("you", "x"))
	}
	done := make(chan error, 1)
	go func() {
		for range during {
			if _, err := r.Append(ctx, posted("you", "x")); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	type start struct {
		past []*pb.Event
		sub  *Sub
	}
	var all []start
	for r.LastSeq() < before+during {
		past, sub, err := r.Subscribe(ctx, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, start{past, sub})
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for i, j := range all {
		r.Unsubscribe(j.sub)
		var seq int64
		next := func(from string, got int64) {
			if seq++; got != seq {
				t.Fatalf("subscriber %d of %d, %s: got event %d, want %d", i+1, len(all), from, got, seq)
			}
		}
		for _, ev := range j.past {
			next("past", ev.Seq)
		}
		for f := range j.sub.C {
			next("live", f.GetEvent().GetSeq())
		}
		if seq != before+during {
			t.Fatalf("subscriber %d of %d ended at event %d", i+1, len(all), seq)
		}
	}
	t.Logf("%d subscribed while events were added", len(all))
}

func TestAnAppendDoesNotWaitForAHistoryRead(t *testing.T) {
	r, _ := open(t)
	mustAppend(t, r, posted("you", "one"))
	// A read that lasts: it waits for a connection to the database, and the only
	// one it may have is held here.
	r.db.SetMaxOpenConns(1)
	held, err := r.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type start struct {
		past []*pb.Event
		sub  *Sub
		err  error
	}
	subscribed := make(chan start, 1)
	go func() {
		past, sub, err := r.Subscribe(ctx, 0, false)
		subscribed <- start{past, sub, err}
	}()
	for r.db.Stats().WaitCount == 0 {
		time.Sleep(time.Millisecond)
	}
	r.db.SetMaxOpenConns(2) // for the append; who waits already goes on waiting
	appended := make(chan error, 1)
	go func() {
		_, err := r.Append(ctx, posted("you", "two"))
		appended <- err
	}()
	select {
	case err := <-appended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the append waited for the history to be read")
	}
	held.Close()
	j := <-subscribed
	if j.err != nil {
		t.Fatal(j.err)
	}
	defer r.Unsubscribe(j.sub)
	if !t.Failed() && (len(j.past) != 2 || j.past[1].Seq != 2) {
		t.Fatalf("past: %v", j.past)
	}
}

func TestOutputReachesSubscribersThatAskAndIsKept(t *testing.T) {
	r, _ := open(t)
	_, sub, _ := r.Subscribe(ctx, 0, true)
	defer r.Unsubscribe(sub)
	for _, line := range []string{"a\n", "b\n", "c\n"} {
		if err := r.AppendOutput(ctx, "run1", pb.OutputStream_OUTPUT_STREAM_STDOUT, []byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if f := <-sub.C; string(f.GetOutput().GetData()) != "a\n" {
		t.Fatalf("live output: %v", f)
	}
	last, err := r.Output(ctx, "run1", 2)
	if err != nil || len(last) != 2 || string(last[0].Data) != "b\n" || string(last[1].Data) != "c\n" {
		t.Fatalf("kept output: %v, %v", last, err)
	}
}

func TestSlowSubscriberIsDroppedNotBlocking(t *testing.T) {
	r, _ := open(t)
	_, sub, _ := r.Subscribe(ctx, 0, false)
	for i := 0; i < subBuffer+1; i++ {
		mustAppend(t, r, posted("you", "x"))
	}
	n := 0
	for range sub.C {
		n++
	}
	if n != subBuffer {
		t.Fatalf("buffered %d before closing, want %d", n, subBuffer)
	}
	r.Unsubscribe(sub) // already dropped: must not panic
}
