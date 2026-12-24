package history

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/internal/benchstartup"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type startup struct {
	started, query, ready, metadata time.Time
}

func (t startup) record() {
	applied := benchstartup.Now()
	benchstartup.Record(benchstartup.HistoryStart, t.started)
	benchstartup.Record(benchstartup.QueryStart, t.query)
	benchstartup.Record(benchstartup.QueryReady, t.ready)
	benchstartup.Record(benchstartup.MetadataReady, t.metadata)
	benchstartup.Record(benchstartup.HistoryApplied, applied)
}

func problem(err error) desktopmodel.SearchProblem {
	if err == nil {
		return ""
	}
	if api.ReasonOf(err) == "invalid_argument" {
		return desktopmodel.SearchInvalid
	}
	return desktopmodel.SearchFailed
}
