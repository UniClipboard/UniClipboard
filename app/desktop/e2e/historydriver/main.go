// The search-contract driver runs the production session with a serial owner.
// Only private fixture values cross stdin and stdout. Never log page content.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	historymodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type counter struct {
	http.RoundTripper
	reads, content atomic.Int64
}

func (c *counter) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/v1/history/search" {
		c.reads.Add(1)
	}
	if strings.HasSuffix(r.URL.Path, "/content") {
		c.content.Add(1)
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
	if len(os.Args) == 3 && os.Args[2] == "delivery" {
		return replaySend(ctx, api.NewClient(os.Args[1]))
	}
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
	var contentReads int64
	for i, criteria := range edits {
		before := calls.reads.Load()
		var states []desktopmodel.HistoryPage
		session.Browse(criteria, historymodel.Reconcile, func() historymodel.Output {
			return historymodel.Output{Publish: func(page desktopmodel.HistoryPage) {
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
		if i == 0 {
			var err error
			contentReads, err = replayDetail(ctx, client, session.Items(), &calls)
			if err != nil {
				return err
			}
		}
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
	ownerStart := calls.reads.Load()
	if err := replayWindows(ctx, client, &calls); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		OwnerPages                                              int64
		Pages                                                   []desktopmodel.HistoryPage
		Reads, ReplacementReads, IndependentReads, ContentReads int64
	}{calls.reads.Load() - ownerStart, pages, settled, replacementReads, independentReads, contentReads})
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
		session.Browse(page.Criteria, historymodel.Reconcile, collectPages(&published))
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

func collectPages(pages *[]desktopmodel.HistoryPage) func() historymodel.Output {
	return func() historymodel.Output {
		return historymodel.Output{Publish: func(p desktopmodel.HistoryPage) {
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
	main.Browse(pages[0].Criteria, historymodel.Reconcile, out)
	if err := deliver(&main); err != nil {
		return 0, err
	}
	main.Select(want)
	panelCtx, closePanel := context.WithCancel(ctx)
	defer closePanel()
	panel := history.New(panelCtx, client, true, post)
	panel.Browse(pages[1].Criteria, historymodel.Reconcile, out)
	var late func()
	select {
	case late = <-owner:
	case <-ctx.Done():
		return 0, errors.New("missing queued panel page")
	}
	closePanel()
	reopened.Browse(pages[0].Criteria, historymodel.Reconcile, out)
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
	main.Browse(pages[0].Criteria, historymodel.Reconcile, out)
	if err := deliver(&main); err != nil {
		return 0, err
	}
	reads := calls.reads.Load() - before
	if reads != 4 || len(visible) != 3 || visible[2].Problem != "" || visible[2].Selected != want || reopened.ActiveID() != pages[0].Rows[0].ID {
		return 0, errors.New("recovery failed to renew just the main window and retain its selection")
	}
	return reads, nil
}

// Exercise the production scheduler without a view. Hold a real completion
// while changing the selection. No fixture bytes may cross stdout.
func replayDetail(ctx context.Context, client *api.Client, items map[string]api.HistoryItem, calls *counter) (int64, error) {
	var ids []string
	for id, it := range items {
		if it.Kind == "text" && len(it.Parts) > 0 && it.Parts[0].MIME == "text/plain" {
			ids = append(ids, id)
		}
	}
	if len(ids) < 2 {
		return 0, errors.New("detail replay requires two text fixtures")
	}
	slices.Sort(ids)
	before := calls.content.Load()
	owner := make(chan func(), 2)
	focus := historymodel.DetailFocus{Items: items, Selected: ids[0], Original: true}
	details := history.Details{Client: client}
	var accepted []string
	output := historymodel.DetailOutput{
		Current: func() historymodel.DetailFocus { return focus },
		Post:    func(done func()) { owner <- done },
		Publish: func(id string, _ bool) { accepted = append(accepted, id) },
	}
	details.Update(ctx, output)
	select {
	case stale := <-owner:
		focus.Selected = ids[1]
		details.Update(ctx, output)
		stale()
		if len(accepted) != 0 {
			return 0, errors.New("obsolete detail reached the binding")
		}
	case <-ctx.Done():
		return 0, errors.New("detail cancellation deadline exceeded")
	}
	select {
	case done := <-owner:
		done()
	case <-ctx.Done():
		return 0, errors.New("replacement detail deadline exceeded")
	}
	v := details.Content[focus.Selected]
	if len(accepted) != 1 || accepted[0] != ids[1] || v.Text == "" || v.Problem != historymodel.ContentOK || len(details.Reads) != 0 {
		return 0, errors.New("replacement detail was not delivered exactly once")
	}
	// Change a metadata revision in an isolated snapshot. A fresh annotation
	// may be due, but the text must be available without a content request.
	updated := maps.Clone(items)
	current := updated[focus.Selected]
	current.Revision++
	updated[current.ID] = current
	details.Reconcile(items, updated, output.Publish)
	focus.Items = updated
	details.Update(ctx, output)
	for len(details.Reads) > 0 {
		select {
		case done := <-owner:
			done()
		case <-ctx.Done():
			return 0, errors.New("metadata refresh deadline exceeded")
		}
	}
	if len(details.Content) != 1 || details.Content[focus.Selected].Text != v.Text || calls.content.Load()-before != 2 {
		return 0, errors.New("metadata change replaced valid history content")
	}
	return calls.content.Load() - before, nil
}
