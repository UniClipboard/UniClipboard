package desktopmodel

// FeedbackSample selects a built-in example. No clipboard data crosses the
// window-to-Helper preview command.
type FeedbackSample struct {
	Kind     string
	Position string
	Seconds  int
	Preview  bool
}
