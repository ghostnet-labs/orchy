// Package model is orchy's one interface to model providers: messages and
// tools in, a reply, tool calls and usage out. The Anthropic and OpenAI
// adapters implement it, and so does Fake for tests.
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	User      Role = "user"
	Assistant Role = "assistant"
)

type StopReason string

const (
	EndTurn   StopReason = "end_turn"
	ToolUse   StopReason = "tool_use"
	MaxTokens StopReason = "max_tokens"
	Refusal   StopReason = "refusal"
)

type Request struct {
	Model     string
	Effort    string // low, medium, high, xhigh, max
	System    string
	Messages  []Message
	Tools     []Tool
	MaxTokens int
	// Keep has the system prompt and tools cached for an hour rather than five
	// minutes, for who is likely to be asked again within it.
	Keep bool
	// OnText, if set, gets the reply's text as it is written.
	OnText func(string)
}

type Message struct {
	Role        Role
	Text        string
	ToolCalls   []ToolCall   // assistant turns
	ToolResults []ToolResult // user turns
	Files       []File       // user turns; shown before the text
	// Raw is the provider's own form of an assistant turn (Response.Raw). Send it
	// back unchanged: a model's thinking is only valid in the turn it came in.
	Raw any
}

// File is a picture or a PDF for the model to look at.
type File struct {
	Name, Type string
	Data       []byte
}

// Shows reports whether a model can be shown a file of a media type as it is.
func Shows(kind string) bool {
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
		return true
	}
	return false
}

type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

type ToolResult struct {
	CallID  string
	Content string
	IsError bool
}

type Usage struct {
	Input, Output, CacheRead, CacheWrite int64
}

type Response struct {
	Text      string
	ToolCalls []ToolCall
	Stop      StopReason
	Usage     Usage
	Micros    int64 // what the call cost, in micro-dollars
	Raw       any   // for Message.Raw
}

// Provider makes calls. A call that fails partway may return both an error and
// a Response, which then holds only what is known of its cost.
type Provider interface {
	Complete(ctx context.Context, req *Request) (*Response, error)
}

// CheckModel refuses a model orchy has no price for: it couldn't hold a cap on
// what it can't count. Which of the others an agent uses is the person's
// choice; Opus is only the default (PLAN: Decided).
func CheckModel(id string) error {
	if _, ok := Cost(id, Usage{}); !ok {
		return fmt.Errorf("orchy has no price for %s, so it can't hold the room's cap; choose another, or add it to internal/model/price.go", id)
	}
	return nil
}

// BelowOpus reports whether a Claude model is a smaller one, which orchy only
// uses where the person chose it.
func BelowOpus(id string) bool {
	return strings.HasPrefix(id, "claude-sonnet-") || strings.HasPrefix(id, "claude-haiku-")
}

// Busy is a provider's answer when it wants fewer calls for a while.
type Busy struct {
	After time.Duration // what it asked for, 0 if it didn't say
	Why   string
}

func (b *Busy) Error() string { return b.Why }
