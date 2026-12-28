package desktopmodel

import (
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// AuditFilter contains the user's choices. The application owns paging and
// converts relative ranges to service timestamps at the start of each query.
type AuditFilter struct {
	Section, TimeRange, Search, Target string
}

// AuditPage borrows immutable traces, details and sample series until the next
// projection. The cursor and the detail cache stay with the application.
type AuditPage struct {
	Traces                                              []engineapi.AuditTraceSummary
	HasMore                                             bool
	Availability                                        engineapi.AuditAvailability
	Loaded, Loading, ListFailed                         bool
	SelectedID, ReturnTraceID                           string
	Detail                                              *engineapi.AuditTraceDetail
	DetailHistoryAvailable, DetailFailed, DetailLoading bool
	DetailLoadingSince                                  time.Time
	ExportSince, WriteSince                             time.Time
	Performance                                         AuditPerformance
}

type AuditPerformance struct {
	BackgroundLoaded        bool
	Data                    engineapi.AuditPluginPerfResult
	Background              engineapi.AuditBackgroundPerfResult
	SinceMs, UntilMs        int64
	Loaded, Loading, Failed bool
	LoadingSince            time.Time
}
