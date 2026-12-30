package clipboardintegration

import (
	"context"
	"encoding/json"
	"testing"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/observability"
)

type applyLogEngine struct {
	failingCaptureEngine
	receipts []engineapi.ReceivedContent
}

func (e *applyLogEngine) ListReceived(context.Context) ([]engineapi.ReceivedContent, error) {
	return e.receipts, nil
}

func TestReceivedApplySkipLocalLog(t *testing.T) {
	for _, reason := range []string{"superseded", "channel_disabled", "local_changed"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			lines := make(chan []byte, 32)
			logs := observability.New(observability.Options{
				Dir: t.TempDir(), Config: observability.Config{Logging: observability.Logging{Level: "info"}},
				LocalOutput: func(line []byte) { lines <- append([]byte(nil), line...) },
			})
			defer logs.Close(context.Background())
			e := new(applyLogEngine)
			b := &failingCaptureBoard{snapshot: clip.Snapshot{CopyID: "1"}}
			c := New(e, b, 0, nil)
			c.logger = logs.Logger()
			c.Initialize(ctx)
			r := engineapi.ReceivedContent{ReceiptID: "private-receipt", ApplyState: engineapi.ApplyAvailable}
			switch reason {
			case "superseded":
				r.AutoApplySuperseded = true
			case "channel_disabled":
				r.ChannelID = "private-channel"
			case "local_changed":
				b.snapshot = clip.Snapshot{CopyID: "2", Parts: []clip.Part{{Format: clip.Text, Data: []byte("private-text")}}}
			}
			e.receipts = []engineapi.ReceivedContent{r}
			for range 20 {
				c.tryApply(ctx)
			}
			if !logs.FlushLocal(ctx) || len(lines) != 1 {
				t.Fatalf("want one skip, got %d", len(lines))
			}
			var record map[string]string
			if err := json.Unmarshal(<-lines, &record); err != nil {
				t.Fatal(err)
			}
			if record["msg"] != "desktop.clipboard_apply" || record["level"] != "INFO" || record["trigger"] != "received" || record["result"] != "skipped" || record["reason"] != reason || len(record) != 6 {
				t.Fatalf("unexpected skip fields for %s", reason)
			}
		})
	}
}
