package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// checkRepeat is a repeat as it is kept, if it can be: it spends with nobody
// there, so it needs a budget of its own, inside the room's daily cap.
func checkRepeat(x *pb.RepeatSet, dailyCap float64) (*pb.RepeatSet, error) {
	days := slices.Clone(x.GetDays())
	slices.Sort(days)
	days = slices.Compact(days)
	text, usd := strings.TrimSpace(x.GetText()), float64(x.GetBudget().GetMicros())/1e6
	switch {
	case text == "":
		return nil, errors.New("say what to do each time")
	case len(days) == 0:
		return nil, errors.New("choose at least one day")
	case days[0] < 0 || days[len(days)-1] > 6 || x.Minute < 0 || x.Minute >= 24*60:
		return nil, errors.New("that isn't a day and time")
	case usd <= 0:
		return nil, errors.New("say what it may cost each time")
	case usd > dailyCap:
		return nil, fmt.Errorf("that is more than the room may spend in a day, $%.2f", dailyCap)
	}
	id := x.RepeatId
	if id == "" {
		id = "R-" + ulid.Make().String()[20:]
	}
	return &pb.RepeatSet{RepeatId: id, Text: text, Days: days, Minute: x.Minute, Budget: x.Budget, Off: x.Off, OpenPr: x.OpenPr}, nil
}
