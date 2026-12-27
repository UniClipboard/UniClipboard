package relay

import (
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

const maxMailboxBackoff = relaycrypto.DefaultTTL / 2

type retrySchedule struct {
	interval time.Duration
}

func retryFloor(err error) time.Duration {
	if failure, ok := errors.AsType[*relayclient.Error](err); ok {
		switch {
		case failure.Status == http.StatusUpgradeRequired:
			return maxMailboxBackoff
		case failure.CredentialUnavailable(), failure.Status == http.StatusForbidden, failure.Status == http.StatusTooManyRequests:
			return 30 * time.Second
		}
	}
	return RetryBackoff
}

func (schedule *retrySchedule) next(floor, ceiling time.Duration) time.Duration {
	schedule.interval = min(max(floor, schedule.interval*2), ceiling)
	jitter := min(schedule.interval/4, ceiling/10)
	return min(schedule.interval, ceiling-jitter) + rand.N(jitter)
}
