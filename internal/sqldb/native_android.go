//go:build amd64 || arm64

package sqldb

// Use Android's libc for sandbox-compatible filesystem calls and the host's
// SQLITE_TMPDIR. The mobile build enables FTS5.
import _ "github.com/mattn/go-sqlite3"

const (
	Driver              = "sqlite3"
	androidWriteOptions = "?_busy_timeout=5000&_journal_mode=WAL&_foreign_keys=on"
	SearchOptions       = "?mode=ro&_busy_timeout=1000&_query_only=on&_foreign_keys=on"
	HistorySearchCache  = "&_cache_size=-256"
	MigrationOptions    = "?mode=ro&_query_only=on&_busy_timeout=5000"
)
