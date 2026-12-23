package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// fallback answers when the model's safety classifiers decline a request by
// mistake. It is an Opus, so a refusal doesn't drop an agent below Opus unless
// the person put it there.
const fallback = "claude-opus-4-8"

// Anthropic calls Claude through the official SDK.
type Anthropic struct{ client anthropic.Client }

// fallbackFor is the model that takes over a request another declined, or "".
// After a Sonnet the API allows only another one, and none after Haiku.
func fallbackFor(id string) string {
	switch {
	case id == "claude-sonnet-5-6", id == "claude-sonnet-5-5":
		return "claude-sonnet-5"
	case id == fallback || BelowOpus(id):
		return ""
	}
	return fallback
}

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
	p := anthropic.BetaMessageNewParams{
		Model:     req.Model,
		MaxTokens: int64(req.MaxTokens),
		// The charter, role and tools are the same on every wake, so they are
		// cached; the automatic marker then caches each step of this wake.
		System:       []anthropic.BetaTextBlockParam{{Text: req.System, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(req.Effort)},
	}
	if req.Keep {
		p.System[0].CacheControl.TTL = anthropic.BetaCacheControlEphemeralTTLTTL1h
	}
	if to := fallbackFor(req.Model); to != "" {
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		p.Fallbacks = anthropic.BetaFallbacksParamUnion{OfBetaFallbackArray: []anthropic.BetaFallbackParam{{Model: anthropic.Model(to)}}}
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

	var msg anthropic.BetaMessage
	stream := a.client.Beta.Messages.NewStreaming(ctx, p)
	defer stream.Close()
	over := false
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return spentOn(&msg), err
		}
		over = over || ev.Type == "message_stop"
		if req.OnText != nil && ev.Type == "content_block_delta" && ev.Delta.Type == "text_delta" {
			req.OnText(ev.Delta.Text)
		}
	}
	if err := stream.Err(); err != nil {
		return spentOn(&msg), readable(err)
	}
	if !over {
		return spentOn(&msg), errors.New("Anthropic's reply was cut off partway")
	}
	return fromMessage(&msg)
}

// listed is when the prices were last looked through. What came out before it
// and has none was left out on purpose.
var listed = time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)

// Unknown names the Claude models that have come out since and that this orchy
// has no price for, so can't run. Asking costs nothing.
func (a *Anthropic) Unknown(ctx context.Context) (names []string, err error) {
	all := a.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for all.Next() {
		if m := all.Current(); !m.CreatedAt.Before(listed) && CheckModel(m.ID) != nil {
			names = append(names, m.DisplayName)
		}
	}
	return names, all.Err()
}

// metered prices a message. Its usage is complete only in the raw form, which
// the SDK keeps up to date as the stream goes on.
func metered(msg *anthropic.BetaMessage) (u Usage, micros int64, ok bool) {
	var raw struct{ Usage json.RawMessage }
	if json.Unmarshal([]byte(msg.RawJSON()), &raw) != nil {
		return u, 0, false
	}
	return Meter(msg.Model, raw.Usage)
}

// spentOn is what is known of the cost of a reply that never finished.
func spentOn(msg *anthropic.BetaMessage) *Response {
	u, micros, ok := metered(msg)
	if !ok {
		return nil
	}
	return &Response{Usage: u, Micros: micros}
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
	for _, f := range m.Files {
		data := base64.StdEncoding.EncodeToString(f.Data)
		if f.Type == "application/pdf" {
			blocks = append(blocks, anthropic.NewBetaDocumentBlock(anthropic.BetaBase64PDFSourceParam{Data: data}))
		} else {
			blocks = append(blocks, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{Data: data, MediaType: anthropic.BetaBase64ImageSourceMediaType(f.Type)}))
		}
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
	var ok bool
	if r.Usage, r.Micros, ok = metered(msg); !ok {
		return nil, fmt.Errorf("orchy can't price this call to %s", msg.Model)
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
	case http.StatusTooManyRequests, 529:
		if strings.Contains(e.RawJSON(), "enforced_spend_limit_reached") {
			break // not until next month; the message says when
		}
		after, _ := strconv.Atoi(e.Response.Header.Get("Retry-After"))
		return &Busy{After: time.Duration(after) * time.Second, Why: "Anthropic is busy or its rate limit is reached; try again in a few minutes"}
	}
	var body struct {
		Error struct{ Message string }
	}
	if json.Unmarshal([]byte(e.RawJSON()), &body) == nil && body.Error.Message != "" {
		return fmt.Errorf("Anthropic answered %d: %s", e.StatusCode, body.Error.Message)
	}
	return fmt.Errorf("Anthropic answered %d", e.StatusCode)
}
