package history

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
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

func Row(item api.HistoryItem, preview engineapi.HistorySearchPreview) desktopmodel.HistoryRow {
	source := item.DeviceID
	if source == "" {
		source = "local"
	}
	if item.Origin == "external" || item.Origin == "migration" {
		source = item.Origin
	}
	row := desktopmodel.HistoryRow{
		ID: item.ID, Kind: item.Kind, Source: source,
		CreatedAt: item.CreatedAt, LastUsedAt: item.LastUsedAt, TotalBytes: item.TotalBytes,
		Tags: item.Tags, Preview: preview,
	}
	if item.Origin == string(engineapi.OriginKindExternal) {
		row.SourceBackendID = item.PluginID
	}
	return row
}
