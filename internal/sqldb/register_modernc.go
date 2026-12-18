//go:build (!android || (!amd64 && !arm64)) && !unic_client

package sqldb

import (
	// Register the driver for database hosts. The Helper uses service IPC.
	_ "modernc.org/sqlite"
)
