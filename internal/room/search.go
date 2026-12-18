package room

import (
	"context"
	"strings"
	"time"
)

// Found is a message that matched a search.
type Found struct {
	Room  string    `json:"room"`
	Name  string    `json:"name"` // the room's
	Seq   int64     `json:"seq"`
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
	Text  string    `json:"text"`
}

// Search returns the newest messages that contain every word of q.
func (r *Room) Search(ctx context.Context, q string, limit int) ([]Found, error) {
	words := strings.Fields(q)
	if len(words) == 0 {
		return nil, nil
	}
	where, args := make([]string, len(words)), make([]any, 0, len(words)+1)
	for i, w := range words {
		where[i] = `text LIKE ? ESCAPE '\'`
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(w)+"%")
	}
	rows, err := r.db.QueryContext(ctx, `SELECT m.seq, m.at, COALESCE(p.name, m.actor), m.text FROM messages m LEFT JOIN members p ON p.member_id = m.actor WHERE `+
		strings.Join(where, " AND ")+` ORDER BY m.seq DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Found
	for rows.Next() {
		f, at := Found{Room: r.ID}, int64(0)
		if err := rows.Scan(&f.Seq, &at, &f.Actor, &f.Text); err != nil {
			return nil, err
		}
		f.At = time.UnixMicro(at)
		out = append(out, f)
	}
	return out, rows.Err()
}
