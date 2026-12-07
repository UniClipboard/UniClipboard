//go:build !android

package mobile

// UpdateAndroidDefaultRoute is a no-op outside GOOS=android builds.
func UpdateAndroidDefaultRoute(_, _ string) {}
