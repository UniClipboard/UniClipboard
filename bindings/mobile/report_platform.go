//go:build !openharmony

package mobile

import "runtime"

const reportPlatform = runtime.GOOS
