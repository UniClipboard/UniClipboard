package clipboardintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

type captureLogEngine struct {
	failingCaptureEngine
	result engineapi.ObservationResult
	err    error
}

func (e *captureLogEngine) ObserveClipboard(context.Context, engineapi.Observation) (engineapi.ObservationResult, error) {
	return e.result, e.err
}

func TestImageCaptureSummary(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	diag := &captureLog{logger: slog.New(slog.NewJSONHandler(&out, nil)), lastLog: make(map[string]time.Time)}
	board := &failingCaptureBoard{snapshot: clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: []byte("private-data")}}}}
	e := &captureLogEngine{}
	c := New(e, board, 0, nil)
	c.diag = diag
	copyImage := func(id string) {
		board.snapshot.CopyID = id
		c.tick(t.Context())
	}
	copyImage("private-baseline")
	e.importErr = &engine.Error{Code: engineapi.CodeLimitExceeded}
	copyImage("private-import")
	e.importErr = nil
	e.err = context.Canceled
	diag.result("observe", "failed", context.Canceled)
	copyImage("private-cancelled")
	copyImage("private-cancelled")
	e.err = nil
	e.result.Disposition = engineapi.DispUnchanged
	copyImage("private-unchanged")
	e.result.Disposition = engineapi.DispEcho
	copyImage("private-echo")
	e.result = engineapi.ObservationResult{Disposition: engineapi.DispDisabled, HistoryID: "private-history"}
	copyImage("private-saved")
	board.snapshot.Parts[0].Format = clip.Text
	board.snapshot.CopyID = "private-text"
	c.tick(t.Context())
	diag.report()
	diag.lastReport = time.Time{}
	diag.report()
	if strings.Contains(out.String(), "private-") {
		t.Fatal("capture diagnostic leaked content or an identifier")
	}
	decoder := json.NewDecoder(&out)
	var reports []map[string]any
	var imageFailures, otherFailures int
	for decoder.More() {
		var row map[string]any
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if row["result"] == "active" {
			reports = append(reports, row)
		} else if row["code"] == "cancelled" {
			if row["content_kind"] == "image" {
				imageFailures++
			} else {
				otherFailures++
			}
		}
	}
	if imageFailures != 1 || otherFailures != 1 || len(reports) != 2 {
		t.Fatalf("image warnings=%d other warnings=%d summaries=%d", imageFailures, otherFailures, len(reports))
	}
	for key, want := range map[string]float64{"image_reads": 7, "image_imports": 5, "image_observations": 2, "image_persisted": 1} {
		if reports[0][key] != want || reports[1][key] != float64(0) {
			t.Errorf("%s = %v then %v, want %v then 0", key, reports[0][key], reports[1][key], want)
		}
	}
}
