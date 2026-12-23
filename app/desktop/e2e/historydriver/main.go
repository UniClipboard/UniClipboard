// The search-contract driver runs the production session with a serial owner.
// Only private fixture values cross stdin and stdout. Never log page content.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type counter struct {
	http.RoundTripper
	reads atomic.Int64
}

func (c *counter) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/v1/history/search" {
		c.reads.Add(1)
	}
	return c.RoundTripper.RoundTrip(r)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var edits []desktopmodel.HistoryCriteria
	if len(os.Args) != 2 || json.NewDecoder(os.Stdin).Decode(&edits) != nil || len(edits) == 0 {
		return errors.New("missing private search fixture")
	}
	client := api.NewClient(os.Args[1])
	var calls counter
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		calls.RoundTripper = next
		return &calls
	})
	var session history.Session
	var previous history.Previous
	owner := make(chan func(), 1)
	var pages []desktopmodel.HistoryPage
	for i, criteria := range edits {
		before := calls.reads.Load()
		var states []desktopmodel.HistoryPage
		search := history.NewSearch(criteria, previous)
		session.Search(ctx, client, search, history.Output{
			Post: func(f func()) { owner <- f },
			Publish: func(page desktopmodel.HistoryPage) bool {
				states = append(states, page)
				return true
			},
		})
		if len(states) != 1 || !states[0].Loading {
			return fmt.Errorf("missing loading state at edit %d", i)
		}
		select {
		case f := <-owner:
			f()
		case <-ctx.Done():
			return errors.New("search driver deadline exceeded")
		}
		if len(states) != 2 || states[1].Loading || states[1].Problem != "" || calls.reads.Load()-before != 1 {
			return fmt.Errorf("expected one accepted page and one read at edit %d", i)
		}
		page := states[1]
		pages = append(pages, page)
		previous = history.Previous{Loaded: true, Key: search.Key, Scope: criteria.Scope, Selected: page.Selected}
	}
	settled := calls.reads.Load()
	replacementReads, err := replaceEdits(ctx, client, pages, &calls)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Pages                   []desktopmodel.HistoryPage
		Reads, ReplacementReads int64
	}{pages, settled, replacementReads})
}

// Hold the owner after a real response. A cancelled read still owns the slot.
// The final edit must start as soon as we dispatch the old completion.
func replaceEdits(ctx context.Context, client *api.Client, pages []desktopmodel.HistoryPage, calls *counter) (int64, error) {
	if len(pages) < 3 || len(pages[0].Rows) < 2 {
		return 0, errors.New("replacement fixture requires multiple matches")
	}
	var session history.Session
	var published []desktopmodel.HistoryPage
	owner := make(chan func(), 1)
	submit := func(page desktopmodel.HistoryPage) {
		session.Search(ctx, client, history.NewSearch(page.Criteria, history.Previous{}), history.Output{
			Post: func(f func()) { owner <- f },
			Publish: func(p desktopmodel.HistoryPage) bool {
				if !p.Loading {
					published = append(published, p)
				}
				return true
			},
		})
	}
	dispatch := func(before func()) error {
		select {
		case completed := <-owner:
			before()
			completed()
			return nil
		case <-ctx.Done():
			return errors.New("replacement deadline exceeded")
		}
	}
	before := calls.reads.Load()
	submit(pages[1])
	if err := dispatch(func() {
		submit(pages[2])
		submit(pages[0])
	}); err != nil {
		return 0, err
	}
	want := pages[0].Rows[1].ID
	if err := dispatch(func() { session.PendingID = want }); err != nil {
		return 0, err
	}
	replaced := calls.reads.Load() - before
	if session.Busy() || session.PendingID != "" || len(published) != 1 || published[0].Problem != "" ||
		published[0].Criteria.Text != pages[0].Criteria.Text || published[0].Selected != want ||
		!published[0].OpenedPending || replaced != 2 {
		return 0, errors.New("replacement published a stale page, lost activation or repeated a read")
	}
	submit(pages[1])
	if err := dispatch(session.Invalidate); err != nil {
		return 0, err
	}
	if session.Busy() || len(published) != 1 || calls.reads.Load()-before != replaced+1 {
		return 0, errors.New("invalidation retained or published the completed read")
	}
	return replaced, nil
}
