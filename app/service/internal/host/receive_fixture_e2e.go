//go:build unic_e2e

package host

import "os"

func downloadsFixture() (dir string, managedCache bool) {
	return os.Getenv("UNIC_E2E_DOWNLOADS_DIR"), os.Getenv("UNIC_E2E_MANAGED_RECEIVE_CACHE") == "true"
}
