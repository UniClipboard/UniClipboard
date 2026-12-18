package desktophost

import (
	"os"
	"runtime"
	"strings"
)

// Set these defaults before the Go and native allocators start. The Helper
// removes only our additions before it can launch unicd or any window role.
// Explicit launch settings are respected. libmalloc may ignore its hints.
const helperDefaults = "UNIC_HELPER_DEFAULTS"

func helperSettings() []string {
	if runtime.GOOS == "darwin" {
		return []string{"GOMAXPROCS", "MallocSpaceEfficient", "MallocMaxMagazines"}
	}
	return []string{"GOMAXPROCS"}
}

func HelperEnvironment(env []string) []string {
	var added []string
	for _, key := range helperSettings() {
		if _, exists := os.LookupEnv(key); !exists {
			env = append(env, key+"=1")
			added = append(added, key)
		}
	}
	return append(env, helperDefaults+"="+strings.Join(added, ","))
}

func RestoreHelperEnvironment() {
	keys := "," + os.Getenv(helperDefaults) + ","
	for _, key := range helperSettings() {
		if strings.Contains(keys, ","+key+",") && os.Getenv(key) == "1" {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Unsetenv(helperDefaults)
}
