//go:build windows

package quickpanel

var allowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")

func grantForeground(pid int) bool {
	ok, _, _ := allowSetForegroundWindow.Call(uintptr(pid))
	return ok != 0
}

// AllowForeground transfers the caller's foreground activation permission to
// its verified panel child before that child restores an external target.
func AllowForeground(pid int) {
	grantForeground(pid)
}

// AllowHoldForeground handles polled holds, which receive no WM_HOTKEY grant.
// Only retry for the same foreground window after panel startup. The unused
// key-up does not release the user's physical modifier.
func AllowHoldForeground(pid int, target Target) {
	retryHoldGrant(pid, target, grantForeground, func() bool {
		h, _, _ := getForeground.Call()
		return h == target.ID && (&windowsPlatform{}).Check(target) == nil
	}, sendMaskKeyUp)
}

func retryHoldGrant(pid int, target Target, grant func(int) bool, current, mask func() bool) {
	if !grant(pid) && target.ID != 0 && current() && mask() && current() {
		grant(pid)
	}
}
