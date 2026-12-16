package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func verifyArm(ctx context.Context, mode string, c *api.Client, r *result, queries int) error {
	if err := verifyHistoryEntries(ctx, c, r); err != nil {
		return err
	}
	if mode == "pre-audit" {
		return nil
	}
	first, err := c.ListAuditTraces(ctx, engineapi.AuditListQuery{Limit: 50})
	if err != nil {
		return err
	}
	r.AuditStatus = first.Availability
	if mode == "current-off" {
		if r.AuditStatus.Status != "unavailable" || len(first.Traces) > 0 {
			return errors.New("audit-disabled control exposed audit traces or advertised an enabled recorder")
		}
		return nil
	}
	if err := verifyAuditTraces(ctx, c, r, first); err != nil {
		return err
	}
	return measureAuditQueries(ctx, c, r, queries)
}

func verifyHistoryEntries(ctx context.Context, c *api.Client, r *result) error {
	history := make(map[string]struct{}, len(r.Submissions))
	for _, s := range r.Submissions {
		history[s.HistoryID] = struct{}{}
	}
	if len(history) != len(r.Submissions) {
		return errors.New("submissions did not produce distinct history IDs")
	}
	for cursor := ""; ; {
		page, err := c.ListHistory(ctx, cursor, "")
		if err != nil {
			return err
		}
		for _, item := range page.Items {
			if _, ok := history[item.ID]; !ok {
				return fmt.Errorf("unexpected or duplicate history ID %q", item.ID)
			}
			delete(history, item.ID)
			r.HistoryCount++
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(history) != 0 {
		return fmt.Errorf("history is missing %d committed submission IDs", len(history))
	}
	return nil
}

func verifyAuditTraces(ctx context.Context, c *api.Client, r *result, first engineapi.AuditListResult) error {
	history := make(map[string]struct{}, len(r.Submissions))
	for _, s := range r.Submissions {
		history[s.HistoryID] = struct{}{}
	}
	for page := first; ; {
		a := page.Availability
		r.AuditStatus = a
		if a.Status != "healthy" || a.Degraded || a.DroppedCount != 0 || a.QueueDepth != 0 {
			return fmt.Errorf("audit was not healthy and drained after recovery: %+v", a)
		}
		for _, tr := range page.Traces {
			if _, ok := history[tr.HistoryID]; !ok || tr.Incomplete || tr.StepCount == 0 {
				return fmt.Errorf("unexpected, duplicate, or incomplete audit trace %q for %q", tr.TraceID, tr.HistoryID)
			}
			delete(history, tr.HistoryID)
			r.AuditTraces++
		}
		if page.NextCursor == "" {
			break
		}
		var err error
		page, err = c.ListAuditTraces(ctx, engineapi.AuditListQuery{Limit: 50, Cursor: page.NextCursor})
		if err != nil {
			return err
		}
	}
	if len(history) != 0 {
		return fmt.Errorf("audit is missing %d committed submission IDs", len(history))
	}
	return nil
}

func measureAuditQueries(ctx context.Context, c *api.Client, r *result, queries int) error {
	for i := range queries {
		started := time.Now()
		page, err := c.ListAuditTraces(ctx, engineapi.AuditListQuery{Limit: 50})
		if err != nil {
			return err
		}
		r.AuditListMS = append(r.AuditListMS, millis(time.Since(started)))
		if len(page.Traces) != min(50, r.AuditTraces) {
			return errors.New("audit first page has the wrong trace count")
		}
		selected := page.Traces[i%len(page.Traces)]
		started = time.Now()
		detail, err := c.GetAuditTrace(ctx, selected.TraceID)
		if err != nil {
			return err
		}
		r.AuditDetailMS = append(r.AuditDetailMS, millis(time.Since(started)))
		if detail.Trace.TraceID != selected.TraceID || len(detail.Steps) != selected.StepCount {
			return errors.New("audit detail does not match the selected trace")
		}
	}
	return nil
}

func auditFiles(dir string) (map[string]int64, error) {
	sizes := make(map[string]int64)
	names := []string{"audit-catalog.sqlite", "audit-catalog.sqlite-wal", "audit-catalog.sqlite-shm", "audit-catalog.sqlite-journal"}
	segments, err := os.ReadDir(filepath.Join(dir, "audit-segments"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, segment := range segments {
		if segment.Type().IsRegular() {
			names = append(names, filepath.Join("audit-segments", segment.Name()))
		}
	}
	for _, name := range names {
		st, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		sizes[name] = st.Size()
	}
	return sizes, nil
}
