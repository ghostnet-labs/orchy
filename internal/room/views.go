package room

import (
	"context"
	"database/sql"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// A view is a table built only from the event log, so it can always be dropped
// and rebuilt by replaying the log. More views join as the features using them
// land (design/data-model.md lists them all).
type view struct {
	name   string
	schema string
	apply  func(ctx context.Context, tx *sql.Tx, ev *pb.Event) error
}

var views = []view{
	{
		name: "members",
		schema: `CREATE TABLE IF NOT EXISTS members (
			member_id  TEXT PRIMARY KEY,
			name       TEXT    NOT NULL,
			role       INTEGER NOT NULL,
			parent_id  TEXT,
			state      INTEGER NOT NULL,
			config     BLOB    NOT NULL, -- orchy.v1.MemberConfig
			joined_seq INTEGER NOT NULL,
			left_seq   INTEGER           -- set once the member leaves; its messages stay
		)`,
		apply: applyMembers,
	},
	{
		name: "messages",
		schema: `CREATE TABLE IF NOT EXISTS messages (
			seq        INTEGER PRIMARY KEY,
			message_id TEXT    NOT NULL,
			at         INTEGER NOT NULL,
			actor      TEXT    NOT NULL,
			thread_id  TEXT,
			kind       INTEGER NOT NULL,
			text       TEXT    NOT NULL
		)`,
		apply: applyMessages,
	},
}

func applyViews(ctx context.Context, tx *sql.Tx, ev *pb.Event) error {
	for _, v := range views {
		if err := v.apply(ctx, tx, ev); err != nil {
			return err
		}
	}
	return nil
}

func applyMembers(ctx context.Context, tx *sql.Tx, ev *pb.Event) error {
	switch b := ev.Body.(type) {
	case *pb.Event_MemberJoined:
		c := b.MemberJoined.GetConfig()
		cfg, err := proto.Marshal(c)
		if err != nil {
			return err
		}
		// Someone who was removed may come back under the same id.
		if _, err := tx.ExecContext(ctx, `DELETE FROM members WHERE member_id = ? AND left_seq IS NOT NULL`, b.MemberJoined.MemberId); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO members (member_id, name, role, parent_id, state, config, joined_seq) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			b.MemberJoined.MemberId, c.GetName(), c.GetRole(), nullable(c.GetParentId()), pb.MemberState_MEMBER_STATE_IDLE, cfg, ev.Seq)
		return err
	case *pb.Event_MemberUpdated:
		c := b.MemberUpdated.GetConfig()
		cfg, err := proto.Marshal(c)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE members SET name = ?, role = ?, parent_id = ?, config = ? WHERE member_id = ?`,
			c.GetName(), c.GetRole(), nullable(c.GetParentId()), cfg, b.MemberUpdated.MemberId)
		return err
	case *pb.Event_MemberStateChanged:
		_, err := tx.ExecContext(ctx, `UPDATE members SET state = ? WHERE member_id = ?`,
			b.MemberStateChanged.State, b.MemberStateChanged.MemberId)
		return err
	case *pb.Event_MemberLeft:
		_, err := tx.ExecContext(ctx, `UPDATE members SET left_seq = ? WHERE member_id = ?`, ev.Seq, b.MemberLeft.MemberId)
		return err
	}
	return nil
}

func applyMessages(ctx context.Context, tx *sql.Tx, ev *pb.Event) error {
	b, ok := ev.Body.(*pb.Event_MessagePosted)
	if !ok {
		return nil
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO messages (seq, message_id, at, actor, thread_id, kind, text) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ev.Seq, b.MessagePosted.MessageId, ev.At.AsTime().UnixMicro(), ev.ActorId, nullable(ev.ThreadId),
		b.MessagePosted.Kind, b.MessagePosted.Text)
	return err
}

// HasMember reports whether id has joined the room and not left.
func (r *Room) HasMember(ctx context.Context, id string) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM members WHERE member_id = ? AND left_seq IS NULL`, id).Scan(&n)
	return n > 0, err
}
