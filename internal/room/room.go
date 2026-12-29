// Package room stores one room's append-only event log in its own SQLite
// database, with views built from the log in the same transaction
// (design/data-model.md).
package room

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	_ "modernc.org/sqlite"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

const schema = `
CREATE TABLE IF NOT EXISTS events (
	seq       INTEGER PRIMARY KEY,
	id        TEXT    NOT NULL UNIQUE,
	at        INTEGER NOT NULL, -- Unix microseconds, UTC
	actor     TEXT    NOT NULL,
	type      TEXT    NOT NULL,
	task_id   TEXT,
	thread_id TEXT,
	run_id    TEXT,
	body      BLOB    NOT NULL  -- the whole orchy.v1.Event
);
CREATE INDEX IF NOT EXISTS events_task   ON events(task_id)   WHERE task_id   IS NOT NULL;
CREATE INDEX IF NOT EXISTS events_thread ON events(thread_id) WHERE thread_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS events_run    ON events(run_id)    WHERE run_id    IS NOT NULL;
CREATE TRIGGER IF NOT EXISTS events_no_update BEFORE UPDATE ON events
	BEGIN SELECT RAISE(ABORT, 'the event log is append-only'); END;
CREATE TRIGGER IF NOT EXISTS events_no_delete BEFORE DELETE ON events
	BEGIN SELECT RAISE(ABORT, 'the event log is append-only'); END;

-- Live output of runs: high-volume, so kept apart from the event log.
CREATE TABLE IF NOT EXISTS run_output (
	seq    INTEGER PRIMARY KEY,
	run_id TEXT    NOT NULL,
	stream INTEGER NOT NULL,
	data   BLOB    NOT NULL,
	at     INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
);
CREATE INDEX IF NOT EXISTS run_output_run ON run_output(run_id, seq);

-- What each run's last model call was shown, as JSON.
CREATE TABLE IF NOT EXISTS run_context (
	run_id TEXT PRIMARY KEY,
	parts  BLOB NOT NULL
);

-- What the person attached to messages. One that was never sent goes after a day.
CREATE TABLE IF NOT EXISTS files (
	id   TEXT PRIMARY KEY,
	name TEXT    NOT NULL,
	type TEXT    NOT NULL,
	data BLOB    NOT NULL,
	at   INTEGER NOT NULL DEFAULT (unixepoch()),
	sent INTEGER NOT NULL DEFAULT 0
);
`

// Room is one room's database. Appends are serialised; reads run alongside them (WAL).
type Room struct {
	ID string
	db *sql.DB

	mu      sync.Mutex // serialises appends; guards lastSeq and subs
	lastSeq int64
	subs    map[*Sub]struct{}

	folded folded
}

// Open opens or creates the room database at path.
func Open(path, roomID string) (*Room, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	r := &Room{ID: roomID, db: db}
	if err := r.init(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open room %s: %w", path, err)
	}
	return r, nil
}

func (r *Room) init() error {
	if _, err := r.db.Exec(schema); err != nil {
		return err
	}
	for _, v := range views {
		if _, err := r.db.Exec(v.schema); err != nil {
			return fmt.Errorf("view %s: %w", v.name, err)
		}
	}
	return r.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&r.lastSeq)
}

// Close closes the database.
func (r *Room) Close() error { return r.db.Close() }

// LastSeq is the sequence number of the newest event, 0 for an empty room.
func (r *Room) LastSeq() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastSeq
}

// Append records ev. The caller sets the actor, the task, thread and run ids
// where they apply, and the body; Append sets the room, seq, id and time, and
// updates every view in the same transaction.
func (r *Room) Append(ctx context.Context, ev *pb.Event) (*pb.Event, error) {
	typ, err := Type(ev)
	if err != nil {
		return nil, err
	}
	if ev.GetActorId() == "" {
		return nil, errors.New("event has no actor")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	ev.RoomId = r.ID
	ev.Seq = r.lastSeq + 1
	ev.Id = ulid.Make().String()
	ev.At = timestamppb.New(time.Now().UTC())
	body, err := proto.Marshal(ev)
	if err != nil {
		return nil, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO events (seq, id, at, actor, type, task_id, thread_id, run_id, body) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.Seq, ev.Id, ev.At.AsTime().UnixMicro(), ev.ActorId, typ,
		nullable(ev.TaskId), nullable(ev.ThreadId), nullable(ev.RunId), body)
	if err != nil {
		return nil, err
	}
	if err := applyViews(ctx, tx, ev); err != nil {
		return nil, fmt.Errorf("event %d (%s): %w", ev.Seq, typ, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	r.lastSeq = ev.Seq
	r.publish(&pb.ServerFrame{Frame: &pb.ServerFrame_Event{Event: ev}}, false)
	return ev, nil
}

// Since returns up to limit events after seq, oldest first; a negative limit means all.
func (r *Room) Since(ctx context.Context, seq int64, limit int) ([]*pb.Event, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT body FROM events WHERE seq > ? ORDER BY seq LIMIT ?`, seq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.Event
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		ev := &pb.Event{}
		if err := proto.Unmarshal(body, ev); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Event returns one event by its id.
func (r *Room) Event(ctx context.Context, id string) (*pb.Event, error) {
	var body []byte
	if err := r.db.QueryRowContext(ctx, `SELECT body FROM events WHERE id = ?`, id).Scan(&body); err != nil {
		return nil, err
	}
	ev := &pb.Event{}
	return ev, proto.Unmarshal(body, ev)
}

// RebuildViews drops every view and rebuilds it by replaying the whole log.
func (r *Room) RebuildViews(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range views {
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+v.name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, v.schema); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT body FROM events ORDER BY seq`)
	if err != nil {
		return err
	}
	var evs []*pb.Event
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			rows.Close()
			return err
		}
		ev := &pb.Event{}
		if err := proto.Unmarshal(body, ev); err != nil {
			rows.Close()
			return err
		}
		evs = append(evs, ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ev := range evs {
		if err := applyViews(ctx, tx, ev); err != nil {
			return fmt.Errorf("replay event %d: %w", ev.Seq, err)
		}
	}
	return tx.Commit()
}

// Type is the event's catalogue name, such as "member.state_changed", taken
// from the name of the body field that is set.
func Type(ev *pb.Event) (string, error) {
	m := ev.ProtoReflect()
	f := m.WhichOneof(m.Descriptor().Oneofs().ByName("body"))
	if f == nil {
		return "", errors.New("event has no body")
	}
	return strings.Replace(string(f.Name()), "_", ".", 1), nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Snapshot writes a copy of the room as it is now to a new file.
func (r *Room) Snapshot(ctx context.Context, path string) error {
	_, err := r.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}
