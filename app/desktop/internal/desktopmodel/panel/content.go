// Package panel defines Quick Panel content and resume values.
package panel

// Kind separates content identity from translated labels.
type Kind string

const (
	Text     Kind = "text"
	RichText Kind = "rich-text"
	Code     Kind = "code"
	Link     Kind = "link"
	Image    Kind = "image"
	File     Kind = "files"
	Folder   Kind = "directory"
)

type Blocker uint8

const (
	Allowed Blocker = iota
	TooFew
	Missing
	NonText
	NoPlainText
)

// Item contains no payload, title, source identifier or image.
// Unknown parts are resolved when the user requests a merge.
type Item struct {
	Kind        Kind
	Lost        bool
	NoPlainText bool
}

// Resume can cross the hidden-window boundary only after a committed
// local merge and a failed paste. It carries no native target or action.
type Resume struct {
	IDs []string
	// Byte lengths locate inputs even when their text contains the separator.
	Sizes       []int
	Items       map[string]Item
	Separator   string
	RequestID   string
	CommittedID string
}

// Separator is shared by the preview and the submitted text.
func Separator(id string) (string, bool) {
	switch id {
	case "nl":
		return "\n", true
	case "blank":
		return "\n\n", true
	case "space":
		return " ", true
	case "comma":
		return ", ", true
	case "tab":
		return "\t", true
	case "none":
		return "", true
	}
	return "", false
}
