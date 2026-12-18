package model

import (
	"encoding/json"
	"strings"
)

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

// Meter reads an Anthropic usage object and prices it. When a request fell
// back to another model, each attempt is billed at its own model's price, and
// the top-level figures cover only the attempt that answered.
func Meter(id string, usage json.RawMessage) (u Usage, micros int64, ok bool) {
	type counts struct {
		Model      string `json:"model"`
		Input      int64  `json:"input_tokens"`
		Output     int64  `json:"output_tokens"`
		CacheRead  int64  `json:"cache_read_input_tokens"`
		CacheWrite int64  `json:"cache_creation_input_tokens"`
		Creation   struct {
			Hour int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
	}
	var all struct {
		counts
		Iterations []counts `json:"iterations"`
	}
	if json.Unmarshal(usage, &all) != nil {
		return u, 0, false
	}
	parts := all.Iterations
	if len(parts) == 0 {
		parts = []counts{all.counts}
	}
	for _, c := range parts {
		if c.Model == "" {
			c.Model = id
		}
		one := Usage{Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite}
		cost, priced := Cost(c.Model, one)
		if !priced {
			return u, micros, false
		}
		// A one-hour cache write costs twice the input price, not 1.25 times it.
		extra, _ := Cost(c.Model, Usage{Input: c.Creation.Hour * 3})
		micros += cost + extra/4
		u.Input += one.Input
		u.Output += one.Output
		u.CacheRead += one.CacheRead
		u.CacheWrite += one.CacheWrite
	}
	return u, micros, true
}
