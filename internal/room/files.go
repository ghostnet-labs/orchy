package room

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// AddFile keeps a file for a message that is still being written.
func (r *Room) AddFile(ctx context.Context, name, kind string, data []byte) (*pb.Attachment, error) {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM files WHERE sent = 0 AND at < unixepoch() - 86400`); err != nil {
		return nil, err
	}
	f := &pb.Attachment{Id: ulid.Make().String(), Name: name, Type: kind, Size: int64(len(data))}
	_, err := r.db.ExecContext(ctx, `INSERT INTO files (id, name, type, data) VALUES (?, ?, ?, ?)`, f.Id, f.Name, f.Type, data)
	return f, err
}

// SendFiles has the room keep files for good, as their message is sent.
func (r *Room) SendFiles(ctx context.Context, ids []string) (out []*pb.Attachment, err error) {
	for _, id := range ids {
		f := &pb.Attachment{Id: id}
		err := r.db.QueryRowContext(ctx, `UPDATE files SET sent = 1 WHERE id = ? RETURNING name, type, length(data)`, id).Scan(&f.Name, &f.Type, &f.Size)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("an attached file isn't here any more; attach it again")
		}
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// File is what is in one.
func (r *Room) File(ctx context.Context, id string) (*pb.Attachment, []byte, error) {
	f, data := &pb.Attachment{Id: id}, []byte(nil)
	err := r.db.QueryRowContext(ctx, `SELECT name, type, data FROM files WHERE id = ?`, id).Scan(&f.Name, &f.Type, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fmt.Errorf("there is no file %q", id)
	}
	f.Size = int64(len(data))
	return f, data, err
}
