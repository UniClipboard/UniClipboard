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
	owner := make(chan func(), 1)
	session := history.New(ctx, client, false, func(f func()) { owner <- f })
	var pages []desktopmodel.HistoryPage
	for i, criteria := range edits {
		before := calls.reads.Load()
		var states []desktopmodel.HistoryPage
		session.Browse(criteria, history.Reconcile, func() history.Output {
			return history.Output{Publish: func(page desktopmodel.HistoryPage) {
				states = append(states, page)
			}}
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
	}
	settled := calls.reads.Load()
	replacementReads, err := replaceEdits(ctx, client, pages, &calls)
	if err != nil {
		return err
	}
	independentReads, err := independentWindows(ctx, client, pages, &calls)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Pages                                     []desktopmodel.HistoryPage
		Reads, ReplacementReads, IndependentReads int64
	}{pages, settled, replacementReads, independentReads})
}

// Hold the owner after a real response. A cancelled read still owns the slot.
// The final edit must start as soon as we dispatch the old completion.
func replaceEdits(ctx context.Context, client *api.Client, pages []desktopmodel.HistoryPage, calls *counter) (int64, error) {
	if len(pages) < 3 || len(pages[0].Rows) < 2 {
		return 0, errors.New("replacement fixture requires multiple matches")
	}
	var published []desktopmodel.HistoryPage
	owner := make(chan func(), 1)
	session := history.New(ctx, client, false, func(f func()) { owner <- f })
	submit := func(page desktopmodel.HistoryPage) {
		session.Browse(page.Criteria, history.Reconcile, collectPages(&published))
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

func collectPages(pages *[]desktopmodel.HistoryPage) func() history.Output {
	return func() history.Output {
		return history.Output{Publish: func(p desktopmodel.HistoryPage) {
			if !p.Loading {
				*pages = append(*pages, p)
			}
		}}
	}
}

// Keep the panel owner stalled on a completed service response while the
// main owner keeps browsing. A new opening gets a different session.
func independentWindows(ctx context.Context, client *api.Client, pages []desktopmodel.HistoryPage, calls *counter) (int64, error) {
	before := calls.reads.Load()
	want := pages[0].Rows[1].ID
	owner := make(chan func(), 4)
	post := func(f func()) { owner <- f }
	main := history.New(ctx, client, false, post)
	reopened := history.New(ctx, client, true, post)
	var visible []desktopmodel.HistoryPage
	out := collectPages(&visible)
	deliver := func(s *history.Session) error {
		for s.Busy() {
			select {
			case f := <-owner:
				f()
			case <-ctx.Done():
				return errors.New("window replay deadline exceeded")
			}
		}
		return nil
	}
	main.Browse(pages[0].Criteria, history.Reconcile, out)
	if err := deliver(&main); err != nil {
		return 0, err
	}
	main.Select(want)
	panelCtx, closePanel := context.WithCancel(ctx)
	defer closePanel()
	panel := history.New(panelCtx, client, true, post)
	panel.Browse(pages[1].Criteria, history.Reconcile, out)
	var late func()
	select {
	case late = <-owner:
	case <-ctx.Done():
		return 0, errors.New("missing queued panel page")
	}
	closePanel()
	reopened.Browse(pages[0].Criteria, history.Reconcile, out)
	if err := deliver(&reopened); err != nil {
		return 0, err
	}
	late()
	if err := deliver(&panel); err != nil {
		return 0, err
	}
	if len(visible) != 2 || main.ActiveID() != want || reopened.ActiveID() != pages[0].Rows[0].ID || panel.ActiveID() != "" {
		return 0, errors.New("closing a panel published its held page or changed another active row")
	}
	main.Recover()
	main.Browse(pages[0].Criteria, history.Reconcile, out)
	if err := deliver(&main); err != nil {
		return 0, err
	}
	reads := calls.reads.Load() - before
	if reads != 4 || len(visible) != 3 || visible[2].Problem != "" || visible[2].Selected != want || reopened.ActiveID() != pages[0].Rows[0].ID {
		return 0, errors.New("recovery failed to renew just the main window and retain its selection")
	}
	return reads, nil
}
