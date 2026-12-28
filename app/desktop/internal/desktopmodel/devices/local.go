package devices

import (
	"runtime"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// LocalInfo supplies the local computer identity when a peer report is unavailable.
func LocalInfo() engineapi.DeviceInfo {
	switch runtime.GOOS {
	case "windows":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSWindows}
	case "darwin":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}
	case "linux":
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux}
	default:
		return engineapi.DeviceInfo{Kind: engineapi.DeviceKindUnknown, OS: engineapi.DeviceOSUnknown}
	}
}
