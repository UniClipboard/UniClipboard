package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type progressWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	writes   int
}

func (w *progressWriter) SetWriteDeadline(d time.Time) error {
	w.deadline = d
	return nil
}

func (w *progressWriter) WriteHeader(code int) {
	if code == http.StatusProcessing && w.deadline.After(time.Now()) && w.Header().Get(UpdateProgressHeader) != "" {
		w.writes++
	}
}

func TestUpdateProgressBoundsOnlyInterimWrites(t *testing.T) {
	w := &progressWriter{ResponseRecorder: httptest.NewRecorder()}
	for n := 1; n <= 2; n++ {
		WriteUpdateProgress(w, int64(n))
		if w.writes != n || !w.deadline.IsZero() || w.Header().Get(UpdateProgressHeader) != "" {
			t.Fatal("progress write was unbounded or leaked into the next response")
		}
	}
	// An unsupported transport cannot safely emit optional progress.
	WriteUpdateProgress(w.ResponseRecorder, 3)
	if w.Code == http.StatusProcessing {
		t.Fatal("unbounded write")
	}
}
