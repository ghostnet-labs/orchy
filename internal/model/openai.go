package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"
)

// OpenAI calls GPT models through the official SDK, on the Responses API.
type OpenAI struct{ client openai.Client }

// NewOpenAI uses key for every call. transport is nil for the network, or a
// stand-in for tests.
func NewOpenAI(key string, transport http.RoundTripper) *OpenAI {
	opts := []option.RequestOption{option.WithAPIKey(key)}
	if transport != nil {
		opts = append(opts, option.WithHTTPClient(&http.Client{Transport: transport}), option.WithMaxRetries(0))
	}
	return &OpenAI{client: openai.NewClient(opts...)}
}

func (o *OpenAI) Complete(ctx context.Context, req *Request) (*Response, error) {
	if err := CheckModel(req.Model); err != nil {
		return nil, err
	}
	p := responses.ResponseNewParams{
		Model:           req.Model,
		MaxOutputTokens: openai.Int(int64(req.MaxTokens)),
		Reasoning:       shared.ReasoningParam{Effort: shared.ReasoningEffort(req.Effort)},
		// Without storage the reasoning comes back encrypted, to be sent again.
		Store: openai.Bool(false),
		// Otherwise the project's own setting applies, which may cost double.
		ServiceTier: responses.ResponseNewParamsServiceTierDefault,
	}
	for _, t := range req.Tools {
		var schema map[string]any
		if err := json.Unmarshal(t.Schema, &schema); err != nil {
			return nil, fmt.Errorf("tool %s: %w", t.Name, err)
		}
		// Strict schemas can't have optional properties, and orchy's do.
		p.Tools = append(p.Tools, responses.ToolParamOfFunctionWithDescription(t.Name, t.Description, schema, false))
	}
	// Not in Instructions: those go after the input, where they are never cached.
	input := responses.ResponseInputParam{responses.ResponseInputItemParamOfMessage(req.System, responses.EasyInputMessageRoleDeveloper)}
	for _, m := range req.Messages {
		items, err := toItems(m)
		if err != nil {
			return nil, err
		}
		input = append(input, items...)
	}
	p.Input.OfInputItemList = input

	stream := o.client.Responses.NewStreaming(ctx, p)
	defer stream.Close()
	var resp *responses.Response
	var failed error
	for stream.Next() {
		switch ev := stream.Current().AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			if req.OnText != nil {
				req.OnText(ev.Delta)
			}
		case responses.ResponseCompletedEvent:
			resp = &ev.Response
		case responses.ResponseIncompleteEvent:
			resp = &ev.Response
		case responses.ResponseFailedEvent:
			resp = &ev.Response
		case responses.ResponseErrorEvent:
			if declined(ev.Code) {
				return &Response{Stop: Refusal}, nil
			}
			failed = fmt.Errorf("OpenAI stopped partway: %s", ev.Message)
		}
	}
	err := stream.Err()
	if err == nil && resp == nil {
		if err = failed; err == nil {
			err = errors.New("OpenAI's reply was cut off partway")
		}
	}
	if err != nil {
		var e *openai.Error
		if errors.As(err, &e) && declined(e.Code) {
			return &Response{Stop: Refusal}, nil
		}
		return nil, readableOpenAI(err)
	}
	return fromResponse(resp)
}

func toItems(m Message) ([]responses.ResponseInputItemUnionParam, error) {
	if m.Role == Assistant {
		raw, ok := m.Raw.([]responses.ResponseInputItemUnionParam)
		if !ok {
			return nil, errors.New("an assistant turn came from another provider")
		}
		return raw, nil
	}
	var items []responses.ResponseInputItemUnionParam
	for _, r := range m.ToolResults {
		out := r.Content
		if r.IsError { // the API has no field for it
			out = "Error: " + out
		}
		item := responses.ResponseInputItemParamOfFunctionCallOutput(out)
		item.OfFunctionCallOutput.CallID = openai.String(r.CallID)
		items = append(items, item)
	}
	if len(m.Files) > 0 {
		var shown responses.ResponseInputMessageContentListParam
		for _, f := range m.Files {
			data := "data:" + f.Type + ";base64," + base64.StdEncoding.EncodeToString(f.Data)
			if f.Type == "application/pdf" {
				shown = append(shown, responses.ResponseInputContentUnionParam{OfInputFile: &responses.ResponseInputFileParam{FileData: openai.String(data), Filename: openai.String(f.Name)}})
			} else {
				shown = append(shown, responses.ResponseInputContentUnionParam{OfInputImage: &responses.ResponseInputImageParam{ImageURL: openai.String(data), Detail: responses.ResponseInputImageDetailAuto}})
			}
		}
		items = append(items, responses.ResponseInputItemParamOfMessage(shown, responses.EasyInputMessageRoleUser))
	}
	if m.Text != "" {
		items = append(items, responses.ResponseInputItemParamOfMessage(m.Text, responses.EasyInputMessageRoleUser))
	}
	return items, nil
}

func fromResponse(resp *responses.Response) (*Response, error) {
	r := &Response{Stop: EndTurn}
	var raw []responses.ResponseInputItemUnionParam
	for _, item := range resp.Output {
		raw = append(raw, param.Override[responses.ResponseInputItemUnionParam](json.RawMessage(item.RawJSON())))
		switch item := item.AsAny().(type) {
		case responses.ResponseFunctionToolCall:
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: item.CallID, Name: item.Name, Input: json.RawMessage(item.Arguments)})
			if r.Stop == EndTurn {
				r.Stop = ToolUse
			}
		case responses.ResponseOutputMessage:
			if r.Text != "" { // a remark before the answer is a message of its own
				r.Text += "\n\n"
			}
			for _, c := range item.Content {
				r.Text += c.Text + c.Refusal
				if c.Type == "refusal" {
					r.Stop = Refusal
				}
			}
		}
	}
	r.Raw = raw

	switch why := resp.IncompleteDetails.Reason; {
	case resp.Status == responses.ResponseStatusCompleted:
	case why == "max_output_tokens":
		r.Stop = MaxTokens
	case why == "content_filter", declined(string(resp.Error.Code)):
		r.Stop = Refusal
	case resp.Error.Message != "":
		return nil, fmt.Errorf("OpenAI stopped partway: %s", resp.Error.Message)
	default:
		return nil, fmt.Errorf("OpenAI left the reply %s %s", resp.Status, why)
	}

	in := resp.Usage.InputTokensDetails
	r.Usage = Usage{Input: resp.Usage.InputTokens - in.CachedTokens - in.CacheWriteTokens, Output: resp.Usage.OutputTokens,
		CacheRead: in.CachedTokens, CacheWrite: in.CacheWriteTokens}
	var ok bool
	if r.Micros, ok = Cost(resp.Model, r.Usage); !ok {
		return nil, fmt.Errorf("orchy can't price this call to %s", resp.Model)
	}
	return r, nil
}

// declined reports whether an error is OpenAI's safety checks refusing the
// request, which it answers as an error and not as a reply.
func declined(code string) bool {
	return code == "cyber_policy" || code == "bio_policy" || code == "misalignment_policy_violation"
}

// readableOpenAI says what to do about the errors a person can fix.
func readableOpenAI(err error) error {
	var e *openai.Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return errors.New("OpenAI refused the key; check orchy's key in the OpenAI console and the Keychain")
	case http.StatusTooManyRequests:
		switch e.Code {
		case "credit_balance_exhausted", "insufficient_quota":
			return errors.New("the OpenAI account has no credit left; add some in the OpenAI console")
		case "organization_spend_limit_exceeded", "project_spend_limit_exceeded", "api_key_spend_limit_exceeded", "organization_usage_limit_exceeded":
			return errors.New("a spending limit set at OpenAI is reached; raise it in the OpenAI console")
		}
		after, _ := strconv.Atoi(e.Response.Header.Get("Retry-After"))
		return &Busy{After: time.Duration(after) * time.Second, Why: "OpenAI is busy or its rate limit is reached; try again in a few minutes"}
	}
	if e.Message != "" {
		return fmt.Errorf("OpenAI answered %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Errorf("OpenAI answered %d", e.StatusCode)
}
