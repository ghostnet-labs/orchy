package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Report is what the whole account has cost this month by Anthropic's own
// count, every key included. It runs hours behind, so orchy's spending since
// is added to it.
type Report struct {
	At    time.Time `json:"at"`    // how far its figures go
	Total float64   `json:"total"` // dollars, before any credits
	Live  float64   `json:"live"`  // orchy's since then
	Keys  []KeyCost `json:"keys"`  // the total by key, most first
}

// KeyCost is one key's part, by the name it has in the Console.
type KeyCost struct {
	Name  string  `json:"name"`
	Spent float64 `json:"spent"`
}

const (
	anthropicAPI  = "https://api.anthropic.com"
	reportEvery   = 10 * time.Minute // it changes a few times a day
	retryEvery    = time.Minute      // after a problem, such as a key to replace
	reportTimeout = 15 * time.Second
)

// account keeps the last report, so that looking at the page doesn't ask again.
type account struct {
	from    time.Time // the month it is for
	asked   time.Time
	report  *Report
	problem string
}

// accountReport is the account's cost since a month began, or nil with why
// there is none. An admin key can do more than read this, so only fetchReport
// sees it, and it only ever reads.
func (s *Server) accountReport(ctx context.Context, from, now time.Time) (*Report, string) {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	every := reportEvery
	if s.account.problem != "" {
		every = retryEvery
	}
	if a := &s.account; !a.from.Equal(from) || now.Sub(a.asked) >= every {
		if !a.from.Equal(from) {
			a.report = nil
		}
		a.from, a.asked, a.problem = from, now, ""
		ctx, cancel := context.WithTimeout(ctx, reportTimeout)
		defer cancel()
		if got, err := s.fetchReport(ctx, from, now); err != nil {
			a.problem = err.Error() // an earlier report still stands, for what it covered
		} else {
			a.report = got
		}
	}
	return s.account.report, s.account.problem
}

var errNoRedirect = errors.New("Anthropic sent the request elsewhere")

func (s *Server) fetchReport(ctx context.Context, from, now time.Time) (*Report, error) {
	key, err := s.AdminKey()
	if err != nil {
		return nil, err
	}
	// Never follow the request, and the key with it, to another address.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return errNoRedirect }}
	get := func(path string, q url.Values, into any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.accountAPI+path+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2026-10-21")
		req.Header.Set("anthropic-beta", "analytics-usage-cost-2026-08-24")
		req.Header.Set("User-Agent", "orchy")
		resp, err := client.Do(req)
		if err != nil {
			return errors.New("Anthropic can't be reached")
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
		case http.StatusUnauthorized:
			return errors.New("Anthropic doesn't accept the admin key; it may have expired")
		case http.StatusForbidden:
			return errors.New("that key may not read the account's costs; it has to be an admin key")
		default:
			return fmt.Errorf("Anthropic answered %d to the cost report", resp.StatusCode)
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(into); err != nil {
			return errors.New("Anthropic's cost report wasn't in a form orchy knows")
		}
		return nil
	}

	byKey, at := map[string]float64{}, time.Time{}
	q := url.Values{"starting_at": {from.Format(time.RFC3339)}, "group_by[]": {"api_key_id"}}
	for page := 0; ; page++ {
		var got struct {
			Data []struct {
				Group struct {
					Key string `json:"api_key_id"`
				} `json:"group"`
				Cost struct {
					Currency, Amount string
				} `json:"cost"`
			} `json:"data"`
			More bool       `json:"has_more"`
			Next string     `json:"next_page"`
			At   *time.Time `json:"data_refreshed_at"`
		}
		if err := get("/v1/organizations/analytics/cost", q, &got); err != nil {
			return nil, err
		}
		if got.At == nil {
			return nil, errors.New("Anthropic has no figures for this month yet")
		}
		for _, row := range got.Data {
			cents, err := strconv.ParseFloat(row.Cost.Amount, 64)
			if err != nil || row.Cost.Currency != "USD" {
				return nil, errors.New("Anthropic's cost report wasn't in a form orchy knows")
			}
			byKey[row.Group.Key] += cents / 100
		}
		if page == 0 {
			at = *got.At
		}
		if !got.More || got.Next == "" {
			break
		}
		if page == 20 {
			return nil, errors.New("Anthropic's cost report was too long to read")
		}
		q.Set("page", got.Next)
	}
	// The report's range ends on the hour.
	if hour := now.Truncate(time.Hour); at.After(hour) {
		at = hour
	}

	// Names are only for show, so without them the ids do.
	names := map[string]string{"": "without a key"}
	var listed struct {
		Data []struct{ ID, Name string } `json:"data"`
	}
	if get("/v1/organizations/api_keys", url.Values{"limit": {"100"}}, &listed) == nil {
		for _, k := range listed.Data {
			names[k.ID] = k.Name
		}
	}
	r := &Report{At: at, Keys: []KeyCost{}}
	for id, usd := range byKey {
		r.Total += usd
		name := names[id]
		if name == "" {
			name = id
		}
		r.Keys = append(r.Keys, KeyCost{name, usd})
	}
	slices.SortFunc(r.Keys, func(a, b KeyCost) int { return cmp.Or(cmp.Compare(b.Spent, a.Spent), cmp.Compare(a.Name, b.Name)) })
	return r, nil
}
