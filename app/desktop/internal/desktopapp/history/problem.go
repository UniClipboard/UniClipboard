package history

// Problem distinguishes temporary preview failures from confirmed loss.
type Problem uint8

const (
	ContentOK Problem = iota
	ReadFailed
	InvalidImage
	NoPreview
	DirectoryUnavailable
	FileUnavailable
	ContentUnavailable
	TooLarge
)
