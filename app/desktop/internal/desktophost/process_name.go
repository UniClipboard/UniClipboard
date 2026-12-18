package desktophost

import "github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"

// roleProcessName returns the short OS process/thread name for a desktop role.
// Names stay within Linux's 15-byte TASK_COMM_LEN-1 limit for PR_SET_NAME.
func roleProcessName(role desktopprocess.Role) string {
	switch role {
	case desktopprocess.Helper:
		return "unic-helper"
	case desktopprocess.GUI:
		return "unic-gui"
	case desktopprocess.QuickPanel:
		return "unic-panel"
	case desktopprocess.Cue:
		return "unic-cue"
	case desktopprocess.Stack:
		return "unic-stack"
	case desktopprocess.Update:
		return "unic-update"
	default:
		return ""
	}
}
