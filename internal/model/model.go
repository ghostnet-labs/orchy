// Package model is orchy's one interface to model providers: messages and
// tools in, a reply, tool calls and usage out. The Anthropic and OpenAI
// adapters implement it, and so does Fake for tests.
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
}

type Message struct {
	Role        Role
	Text        string
	ToolCalls   []ToolCall   // assistant turns
	ToolResults []ToolResult // user turns
	// Raw is the provider's own form of an assistant turn (Response.Raw). Send it
	// back unchanged: a model's thinking is only valid in the turn it came in.
	Raw any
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

type Provider interface {
	Complete(ctx context.Context, req *Request) (*Response, error)
}

// CheckModel refuses any Claude model below Opus (PLAN: Decided). Other
// providers' models pass.
func CheckModel(id string) error {
	if !strings.HasPrefix(id, "claude-") {
		return nil
	}
	for _, family := range []string{"claude-opus-", "claude-fable-", "claude-mythos-"} {
		if strings.HasPrefix(id, family) {
			return nil
		}
	}
	return fmt.Errorf("%s is below Opus; orchy runs Claude models at Opus or above, and lowers effort to save cost", id)
}
