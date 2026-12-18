package room

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Part is one piece of what an agent had in front of it.
type Part struct {
	Kind string `json:"kind"` // system, tools, brief, said, result
	Name string `json:"name"`
	Text string `json:"text"`
}

// SaveContext keeps what a run's last model call was shown. It is apart from
// the event log: large, and wanted only by whoever looks into the run.
func (r *Room) SaveContext(ctx context.Context, run string, parts []Part) error {
	data, err := json.Marshal(parts)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO run_context (run_id, parts) VALUES (?, ?) ON CONFLICT (run_id) DO UPDATE SET parts = excluded.parts`, run, data)
	return err
}

// Context is what SaveContext kept, or nothing for a run from before it did.
func (r *Room) Context(ctx context.Context, run string) (parts []Part, err error) {
	var data []byte
	err = r.db.QueryRowContext(ctx, `SELECT parts FROM run_context WHERE run_id = ?`, run).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parts, json.Unmarshal(data, &parts)
}
