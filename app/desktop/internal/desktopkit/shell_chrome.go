package desktopkit

// ShellChrome holds the unified main-window chrome dimensions in DIPs.
type ShellChrome struct {
	TitleBarHeight         float32
	ToolbarPadLeft         float32
	ActivityRailWidth      float32
	ActivityButtonSize     float32
	ActivityButtonRadius   float32
	ActivityButtonGap      float32
	ActivityIconSize       float32
	ActivityPadTop         float32
	ActivityPadBottom      float32
	SidebarWidth           float32
	StandaloneSidebarWidth float32
	UltraNarrowDrawerWidth float32
}

// DefaultShellChrome returns the unified main-window chrome dimensions.
func DefaultShellChrome() ShellChrome {
	return ShellChrome{
		TitleBarHeight:         44,
		ToolbarPadLeft:         10,
		ActivityRailWidth:      48,
		ActivityButtonSize:     38,
		ActivityButtonRadius:   9,
		ActivityButtonGap:      6,
		ActivityIconSize:       17,
		ActivityPadTop:         6,
		ActivityPadBottom:      8,
		SidebarWidth:           196,
		StandaloneSidebarWidth: 232,
		UltraNarrowDrawerWidth: 244,
	}
}
