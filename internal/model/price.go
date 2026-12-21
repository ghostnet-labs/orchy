package model

import (
	"encoding/json"
	"fmt"
	"strings"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// price is in dollars per million tokens, which is also micro-dollars per token.
type price struct{ in, out, cacheRead, cacheWrite float64 }

// List prices on 2026-12-21; cache writes are Anthropic's 5-minute kind and
// OpenAI's 30-minute one.
var prices = map[string]price{
	"claude-opus-5-6":   {4, 20, 0.20, 5},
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
	"claude-sonnet-5-6": {2, 10, 0.10, 2.5},
	"claude-sonnet-5-5": {2, 10, 0.10, 2.5},
	"claude-sonnet-5":   {2, 10, 0.20, 2.5},
	"claude-haiku-5-5":  {0.10, 0.50, 0.01, 0.125},

	"gpt-6.3-astra": {8, 40, 0.40, 10},
	"gpt-6.2-sol":   {2, 10, 0.10, 2.5},
}

// longPrices are for a whole call whose prompt, cached tokens included, is
// longer than over.
var longPrices = map[string]struct {
	over int64
	price
}{
	"claude-haiku-5-5": {100_000, price{0.50, 2.50, 0.05, 0.625}},
	"gpt-6.3-astra":    {272_000, price{16, 60, 0.80, 20}},
	"gpt-6.2-sol":      {272_000, price{4, 15, 0.20, 5}},
}

// What new members run on. The person chose Sonnet for the Director on
// 2026-12-21; summaries and everyone else stay on Opus.
const (
	Default         = "claude-opus-5-6"
	DefaultDirector = "claude-sonnet-5-6"
)

// LeastEffort is the lowest effort a model is run at here, so that a member
// isn't set to do its work carelessly: medium for Opus, high for Sonnet.
func LeastEffort(id string) pb.Effort {
	switch {
	case strings.HasPrefix(id, "claude-opus-"):
		return pb.Effort_EFFORT_MEDIUM
	case strings.HasPrefix(id, "claude-sonnet-"):
		return pb.Effort_EFFORT_HIGH
	}
	return pb.Effort_EFFORT_LOW
}

// CheckEffort refuses less than LeastEffort. One that isn't set is the usual.
func CheckEffort(id string, e pb.Effort) error {
	if e != pb.Effort_EFFORT_UNSPECIFIED && e < LeastEffort(id) {
		name, least := "Opus", "medium"
		if strings.HasPrefix(id, "claude-sonnet-") {
			name, least = "Sonnet", "high"
		}
		return fmt.Errorf("%s runs at %s effort or above here", name, least)
	}
	return nil
}

// Choice is a model the person can give an agent. Each provider's first is its
// default.
type Choice struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Provider string  `json:"provider"`
	Note     string  `json:"note"`
	In       float64 `json:"in"` // dollars per million tokens
	Out      float64 `json:"out"`
}

// Choices are the current models, with what they cost. Older ones still work
// where they are already set.
func Choices() []Choice {
	out := []Choice{
		{ID: Default, Name: "Opus 5.6", Provider: "anthropic", Note: "the default"},
		{ID: "claude-fable-5-2", Name: "Fable 5.2", Provider: "anthropic", Note: "the most capable, for the hardest work"},
		{ID: DefaultDirector, Name: "Sonnet 5.6", Provider: "anthropic", Note: "the Director's default, cheaper"},
		{ID: "claude-haiku-5-5", Name: "Haiku 5.5", Provider: "anthropic", Note: "cheapest, for simple work"},
		{ID: "claude-opus-5-5", Name: "Opus 5.5", Provider: "anthropic", Note: "the Opus before"},
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Provider: "openai", Note: "OpenAI's most capable"},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol", Provider: "openai", Note: "faster and cheaper"},
	}
	for i := range out {
		p := prices[out[i].ID]
		out[i].In, out[i].Out = p.in, p.out
	}
	return out
}

// Cost prices a call in micro-dollars. It reports false for a model with no
// known price: orchy can't hold a cap on spending it can't count.
func Cost(id string, u Usage) (int64, bool) {
	name := id
	p, ok := prices[id]
	if !ok {
		// An API may answer with a dated id, such as claude-opus-4-8-20260401 or
		// gpt-6.3-astra-2026-12-11.
		for known := range prices {
			if date, found := strings.CutPrefix(id, known+"-"); found && len(strings.ReplaceAll(date, "-", "")) == 8 && strings.Trim(date, "0123456789-") == "" {
				name, p, ok = known, prices[known], true
			}
		}
	}
	if !ok {
		return 0, false
	}
	if long, tiered := longPrices[name]; tiered && u.Input+u.CacheRead+u.CacheWrite > long.over {
		p = long.price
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
