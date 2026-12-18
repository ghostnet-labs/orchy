package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// fallback answers when the model's safety classifiers decline a request by
// mistake. It is an Opus, so a refusal never drops a crew below Opus.
const fallback = "claude-opus-4-8"

// Anthropic calls Claude through the official SDK.
type Anthropic struct{ client anthropic.Client }

// NewAnthropic uses key for every call. transport is nil for the network, or a
// cassette in tests.
func NewAnthropic(key string, transport http.RoundTripper) *Anthropic {
	opts := []option.RequestOption{option.WithAPIKey(key)}
	if transport != nil {
		opts = append(opts, option.WithHTTPClient(&http.Client{Transport: transport}), option.WithMaxRetries(0))
	}
	return &Anthropic{client: anthropic.NewClient(opts...)}
}

func (a *Anthropic) Complete(ctx context.Context, req *Request) (*Response, error) {
	if err := CheckModel(req.Model); err != nil {
		return nil, err
	}
	if _, ok := Cost(req.Model, Usage{}); !ok {
		return nil, fmt.Errorf("orchy has no price for %s, so it can't hold the room's cap; add it to internal/model/price.go", req.Model)
	}
	p := anthropic.BetaMessageNewParams{
		Model:     req.Model,
		MaxTokens: int64(req.MaxTokens),
		// The charter, role and tools are the same on every wake, so they are
		// cached; the automatic marker then caches each step of this wake.
		System:       []anthropic.BetaTextBlockParam{{Text: req.System, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(req.Effort)},
	}
	if req.Model != fallback {
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		p.Fallbacks = anthropic.BetaFallbacksParamUnion{OfBetaFallbackArray: []anthropic.BetaFallbackParam{{Model: fallback}}}
	}
	for _, t := range req.Tools {
		var schema struct {
			Properties any      `json:"properties"`
			Required   []string `json:"required"`
		}
		if err := json.Unmarshal(t.Schema, &schema); err != nil {
			return nil, fmt.Errorf("tool %s: %w", t.Name, err)
		}
		p.Tools = append(p.Tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name: t.Name, Description: anthropic.String(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{Properties: schema.Properties, Required: schema.Required},
		}})
	}
	for _, m := range req.Messages {
		mp, err := toParam(m)
		if err != nil {
			return nil, err
		}
		p.Messages = append(p.Messages, mp)
	}

	msg, err := a.client.Beta.Messages.New(ctx, p)
	if err != nil {
		return nil, readable(err)
	}
	return fromMessage(msg)
}

func toParam(m Message) (anthropic.BetaMessageParam, error) {
	if m.Role == Assistant {
		raw, ok := m.Raw.(anthropic.BetaMessageParam)
		if !ok {
			return raw, errors.New("an assistant turn came from another provider")
		}
		return raw, nil
	}
	var blocks []anthropic.BetaContentBlockParamUnion
	for _, r := range m.ToolResults { // results come before any text
		blocks = append(blocks, anthropic.NewBetaToolResultBlock(r.CallID, r.Content, r.IsError))
	}
	if m.Text != "" {
		blocks = append(blocks, anthropic.NewBetaTextBlock(m.Text))
	}
	return anthropic.NewBetaUserMessage(blocks...), nil
}

func fromMessage(msg *anthropic.BetaMessage) (*Response, error) {
	r := &Response{Raw: msg.ToParam(), Stop: StopReason(msg.StopReason)}
	for _, b := range msg.Content {
		switch b := b.AsAny().(type) {
		case anthropic.BetaTextBlock:
			r.Text += b.Text
		case anthropic.BetaToolUseBlock:
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: b.ID, Name: b.Name, Input: json.RawMessage(b.JSON.Input.Raw())})
		}
	}
	// With a fallback, each attempt is billed at its own model's price, and the
	// top-level usage covers only the attempt that answered.
	add := func(id string, u Usage) error {
		c, ok := Cost(id, u)
		if !ok {
			return fmt.Errorf("orchy has no price for %s, which answered this call", id)
		}
		r.Micros += c
		r.Usage.Input += u.Input
		r.Usage.Output += u.Output
		r.Usage.CacheRead += u.CacheRead
		r.Usage.CacheWrite += u.CacheWrite
		return nil
	}
	for _, it := range msg.Usage.Iterations {
		u := Usage{Input: it.InputTokens, Output: it.OutputTokens, CacheRead: it.CacheReadInputTokens, CacheWrite: it.CacheCreationInputTokens}
		id := it.Model
		if id == "" {
			id = msg.Model
		}
		if err := add(id, u); err != nil {
			return nil, err
		}
	}
	if len(msg.Usage.Iterations) == 0 {
		u := msg.Usage
		if err := add(msg.Model, Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens}); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// readable says what to do about the errors a person can fix.
func readable(err error) error {
	var e *anthropic.Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return errors.New("Anthropic refused the key; check orchy's key in the Anthropic console and the Keychain")
	case http.StatusTooManyRequests:
		return errors.New("Anthropic's rate limit is reached; try again in a minute")
	}
	var body struct {
		Error struct{ Message string }
	}
	if json.Unmarshal([]byte(e.RawJSON()), &body) == nil && body.Error.Message != "" {
		return fmt.Errorf("Anthropic answered %d: %s", e.StatusCode, body.Error.Message)
	}
	return fmt.Errorf("Anthropic answered %d", e.StatusCode)
}
