//go:build android || openharmony

package observability

// The OpenHarmony toolchain reports runtime.GOOS as linux.
const logDirChmodByFD = true
