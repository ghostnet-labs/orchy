// trialroom makes a room with nobody in it, for scripts/release.py to see it
// come through an update. Usage: go run ./scripts/trialroom <file>.sqlite
package main

import (
	"context"
	"log"
	"os"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func main() {
	r, err := room.Open(os.Args[1], "trial")
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Append(context.Background(), &pb.Event{ActorId: "you", Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "Trial"}}}); err != nil {
		log.Fatal(err)
	}
}
