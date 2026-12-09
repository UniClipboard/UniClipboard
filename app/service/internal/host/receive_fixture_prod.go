//go:build !unic_e2e

package host

func downloadsFixture() (dir string, managedCache bool) { return "", false }
