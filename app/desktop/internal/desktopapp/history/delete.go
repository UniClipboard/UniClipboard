package history

import (
	"context"
	"errors"
	"slices"

	api "github.com/uniclipboard/unic/internal/localapi"
)

type deleteTarget struct {
	id       string
	revision uint64
}

// PrepareDelete validates the whole selection before issuing the first write.
// A selection uses exactly the reviewed revisions. Only ClearSnapshot retries a conflict.
func (s *Session) PrepareDelete(ids []string) func(context.Context) error {
	targets := make([]deleteTarget, 0, len(ids))
	for _, id := range ids {
		item, ok := s.items[id]
		if !ok {
			return nil
		}
		targets = append(targets, deleteTarget{id: id, revision: item.Revision})
	}
	return func(ctx context.Context) error {
		for _, item := range targets {
			if err := s.client.DeleteHistory(ctx, item.id, item.revision); err != nil {
				return err
			}
		}
		return nil
	}
}

// ConfirmDeleted is called only for a completed main-window confirmation.
// The panel follows its own index on the next reconciled page.
func (s *Session) ConfirmDeleted(ids []string) {
	if !s.panel && slices.Contains(ids, s.selected) {
		s.DeletedID = s.selected
	}
}

// ClearSnapshot resolves the complete current history before deleting
// any record. Entries committed after the first page do not join this action.
func ClearSnapshot(ctx context.Context, client *api.Client) (deleted, total int, err error) {
	var targets []deleteTarget
	cursor := ""
	for {
		page, listErr := client.QueryHistory(ctx, api.HistoryQuery{Limit: 200, Cursor: cursor})
		if listErr != nil {
			return 0, 0, listErr
		}
		for _, item := range page.Items {
			targets = append(targets, deleteTarget{id: item.ID, revision: item.Revision})
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			return 0, 0, errors.New("history cursor did not advance")
		}
		cursor = page.NextCursor
	}
	total = len(targets)
	for _, item := range targets {
		deleteErr := client.DeleteHistory(ctx, item.id, item.revision)
		if api.ReasonOf(deleteErr) == "conflict" {
			current, getErr := client.GetHistory(ctx, item.id)
			if getErr == nil {
				deleteErr = client.DeleteHistory(ctx, item.id, current.Revision)
			} else {
				deleteErr = getErr
			}
		}
		if deleteErr != nil && api.ReasonOf(deleteErr) != "not_found" {
			return deleted, total, deleteErr
		}
		deleted++
	}
	return deleted, total, nil
}
