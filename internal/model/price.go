package model

import "strings"

// price is in dollars per million tokens, which is also micro-dollars per token.
type price struct{ in, out, cacheRead, cacheWrite float64 }

// Anthropic's list prices on 2026-12-18; cache writes are the 5-minute kind.
var prices = map[string]price{
	"claude-opus-5-5":   {4, 20, 0.20, 5},
	"claude-opus-5":     {5, 25, 0.50, 6.25},
	"claude-opus-4-8":   {5, 25, 0.50, 6.25},
	"claude-opus-4-7":   {5, 25, 0.50, 6.25},
	"claude-opus-4-6":   {5, 25, 0.50, 6.25},
	"claude-fable-5-2":  {8, 40, 0.20, 10},
	"claude-mythos-5-2": {8, 40, 0.20, 10},
	"claude-fable-5-1":  {10, 50, 0.25, 12.5},
	"claude-mythos-5-1": {10, 50, 0.25, 12.5},
	"claude-fable-5":    {10, 50, 1, 12.5},
}

// Cost prices a call in micro-dollars. It reports false for a model with no
// known price: orchy can't hold a cap on spending it can't count.
func Cost(id string, u Usage) (int64, bool) {
	p, ok := prices[id]
	if !ok {
		// The API may answer with a dated id such as claude-opus-4-8-20260401.
		for known := range prices {
			if date, found := strings.CutPrefix(id, known+"-"); found && len(date) == 8 && strings.Trim(date, "0123456789") == "" {
				p, ok = prices[known], true
			}
		}
	}
	if !ok {
		return 0, false
	}
	c := float64(u.Input)*p.in + float64(u.Output)*p.out + float64(u.CacheRead)*p.cacheRead + float64(u.CacheWrite)*p.cacheWrite
	return int64(c + 0.5), true
}
