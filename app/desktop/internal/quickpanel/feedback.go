package quickpanel

import "github.com/uniclipboard/unic/app/desktop/internal/passivewindow"

// FeedbackDisplay uses the existing native platform on the resident thread.
type FeedbackDisplay interface {
	FeedbackBounds(width, height int) (FeedbackBounds, bool)
	StaticFeedback() bool
	OpenFeedback(FeedbackBounds) *passivewindow.Surface
}

// FeedbackBounds uses platform window coordinates, including AppKit's lower-left origin.
type FeedbackBounds struct {
	Rect
	Scale       int
	Left, Above bool
}

func feedbackBounds(cursor Point, work Rect, width, height int) (FeedbackBounds, bool) {
	if work.Width < width+12 || work.Height < height+12 {
		return FeedbackBounds{}, false
	}
	pos := PlaceBesideCursor(cursor, work, width, height, Point{18, 18}, 6)
	return FeedbackBounds{Rect: Rect{pos.X, pos.Y, width, height}, Scale: 1, Left: pos.X < cursor.X, Above: pos.Y < cursor.Y}, true
}
