package audit

import (
	"context"
	"io"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

// Destination owns the native dialog and atomic publication. An empty path
// with no error means the user cancelled. Only the application sees the query.
type Destination func(context.Context, string, func(io.Writer) error) (string, error)

type Session interface {
	Export(format string, selected bool, finished func(string, bool))
	SaveRetention(days int, finished func(bool))
	Clear(finished func(bool))
	ApplyRange(start, end string) bool
	Visible() bool
	Show(filter desktopmodel.AuditFilter, window, runtime string)
	Hide()
	Changed(recovery bool)
	Deadline() time.Time
	Update()
	Refresh(filter desktopmodel.AuditFilter, window, runtime string)
	SetDestination(save Destination)
	More()
	Select(id string, related bool)
}
