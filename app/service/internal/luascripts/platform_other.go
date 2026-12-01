//go:build !windows

package luascripts

import "runtime"

func nativeHostArch() string { return runtime.GOARCH }
