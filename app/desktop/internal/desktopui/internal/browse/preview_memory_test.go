package browse

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
)

type previewJobs struct {
	history.Previews
	pending int
	done    func()
}

func (j *previewJobs) Pending() int { return j.pending }
func (j *previewJobs) Update(_ context.Context, out history.DetailOutput) {
	j.done = out.ImageDone
}

func TestPreviewHeapWaitsForLastImageAndPendingReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		jobs := &previewJobs{pending: 1}
		v := View{Context: t.Context(), Details: jobs}
		v.LoadDetail()
		jobs.done()
		if !v.PreviewHeapDue.IsZero() {
			t.Fatal("disabled collection scheduled a wake")
		}
		v.PreviewHeapDelay = time.Second
		jobs.done()
		time.Sleep(750 * time.Millisecond)
		jobs.done()
		time.Sleep(500 * time.Millisecond)
		if time.Until(v.PreviewHeapDue) != 500*time.Millisecond {
			t.Fatal("image burst did not extend the quiet period")
		}
		time.Sleep(time.Second)
		v.ReleasePreviewHeap()
		if v.PreviewHeapDue.IsZero() {
			t.Fatal("consumed deadline with a read pending")
		}
		jobs.pending = 0
		v.ReleasePreviewHeap()
		if !v.PreviewHeapDue.IsZero() {
			t.Fatal("settled preview retained its deadline")
		}
	})
}
