package room

import (
	"context"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// subBuffer is how far a subscriber may fall behind before it is dropped and
// must subscribe again from the last seq it saw.
const subBuffer = 1024

// Sub receives a room's events and live output as they happen. C is closed when
// the subscriber falls too far behind or cancels.
type Sub struct {
	C      <-chan *pb.ServerFrame
	c      chan *pb.ServerFrame
	output bool
}

// Subscribe returns the events after seq and a Sub that receives everything
// appended from then on, with no gap or overlap between the two.
func (r *Room) Subscribe(ctx context.Context, after int64, withOutput bool) ([]*pb.Event, *Sub, error) {
	// A long history is read while appends go on; only what they added meanwhile
	// is read with them held.
	past, err := r.Since(ctx, after, -1)
	if err != nil {
		return nil, nil, err
	}
	if len(past) > 0 {
		after = past[len(past)-1].Seq
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if after < r.lastSeq {
		rest, err := r.Since(ctx, after, -1)
		if err != nil {
			return nil, nil, err
		}
		past = append(past, rest...)
	}
	c := make(chan *pb.ServerFrame, subBuffer)
	s := &Sub{C: c, c: c, output: withOutput}
	if r.subs == nil {
		r.subs = map[*Sub]struct{}{}
	}
	r.subs[s] = struct{}{}
	return past, s, nil
}

// Watched reports whether a UI is showing the room: only they ask for output.
func (r *Room) Watched() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for s := range r.subs {
		if s.output {
			return true
		}
	}
	return false
}

// Unsubscribe stops s and closes its channel.
func (r *Room) Unsubscribe(s *Sub) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.subs[s]; ok {
		delete(r.subs, s)
		close(s.c)
	}
}

// publish sends f to every subscriber; the caller holds r.mu.
func (r *Room) publish(f *pb.ServerFrame, isOutput bool) {
	for s := range r.subs {
		if isOutput && !s.output {
			continue
		}
		select {
		case s.c <- f:
		default:
			delete(r.subs, s)
			close(s.c)
		}
	}
}

// AppendOutput stores a chunk of a run's live output (kept apart from the
// event log; design/data-model.md) and sends it to subscribers that asked for it.
func (r *Room) AppendOutput(ctx context.Context, runID string, stream pb.OutputStream, data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.db.ExecContext(ctx, `INSERT INTO run_output (run_id, stream, data) VALUES (?, ?, ?)`, runID, stream, data)
	if err != nil {
		return err
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return err
	}
	r.publish(&pb.ServerFrame{Frame: &pb.ServerFrame_Output{Output: &pb.OutputChunk{
		RoomId: r.ID, RunId: runID, Seq: seq, Stream: stream, Data: data}}}, true)
	return nil
}

// Output returns up to limit chunks of a run's output, newest last.
func (r *Room) Output(ctx context.Context, runID string, limit int) ([]*pb.OutputChunk, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT seq, stream, data FROM (SELECT seq, stream, data FROM run_output WHERE run_id = ? ORDER BY seq DESC LIMIT ?) ORDER BY seq`,
		runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.OutputChunk
	for rows.Next() {
		c := &pb.OutputChunk{RoomId: r.ID, RunId: runID}
		if err := rows.Scan(&c.Seq, &c.Stream, &c.Data); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
