//go:build !linux || (!amd64 && !arm64)

package display

func LinuxRuntime() Server { return Unknown }
