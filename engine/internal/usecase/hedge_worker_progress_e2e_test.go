package usecase

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
)

type workerProgressSample struct {
	At, Consumed int64
}

func workerProgressCase(scenario string) bool {
	return scenario == "png_progress" || scenario == "png_progress_missing"
}

func checkWorkerProgress(r workerRow) string {
	frames := r.Receiver.Worker.PNGProgress
	if len(frames) < 3 || frames[0].Consumed < 1024 || frames[0].At < r.Sender.Start ||
		time.Duration(frames[0].At-r.Sender.Start) >= delivery.HedgeSilence ||
		time.Duration(r.Sender.End-r.Sender.Start) <= delivery.HedgeSilence {
		return "PNG fixture did not deliver early progress over a slow send"
	}
	last := frames[0]
	for _, next := range frames[1:] {
		gap := time.Duration(next.At - last.At)
		if gap <= 0 || gap >= delivery.HedgeSilence || next.Consumed-last.Consumed < 1024 || next.Consumed > int64(r.PlainBytes) {
			return "PNG fixture did not report continuously advancing consumed bytes"
		}
		last = next
	}

	if r.Scenario == "png_progress" && (r.After.Held != 0 || r.After.Used != 0 ||
		r.After.Available != r.Before.Available || r.After.Cloud.SettleCalls != 0) {
		return "steady PNG progress caused a Relay balance change"
	}
	return ""
}
