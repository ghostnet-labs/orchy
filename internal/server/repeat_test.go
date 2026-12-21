package server

import (
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestARepeatNeedsADayAndABudgetInsideTheCap(t *testing.T) {
	ok := func(days []int32, minute int32, usd int64, text string) bool {
		x, err := checkRepeat(&pb.RepeatSet{Text: text, Days: days, Minute: minute, Budget: &pb.Money{Micros: usd * 1_000_000}}, 20)
		return err == nil && x.RepeatId != ""
	}
	if !ok([]int32{1, 1, 5}, 540, 5, "x") {
		t.Error("a good one was refused")
	}
	if ok(nil, 540, 5, "x") || ok([]int32{7}, 540, 5, "x") || ok([]int32{1}, 1440, 5, "x") || ok([]int32{1}, 540, 0, "x") || ok([]int32{1}, 540, 21, "x") || ok([]int32{1}, 540, 5, " ") {
		t.Error("a bad one was taken")
	}
}
