package history

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/wire"
)

func (s *Session) CopySample(text string, done func(error)) {
	request := wire.NewID()
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		defer cancel()
		snap := clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(text)}}}
		out, err := s.client.Submit(ctx, api.SubmitInput{RequestID: request, Snapshot: snap})
		s.post(func() {
			if err == nil {
				if out.HistoryID != "" {
					s.PendingID = string(out.HistoryID)
				}
				s.Reload()
			}
			done(err)
		})
	}()
}
