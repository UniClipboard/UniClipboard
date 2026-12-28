package desktopmodel

// SetupState excludes editor contents, source credentials and migration handles.
type SetupState struct {
	Stage, Source                                                      string
	Problem                                                            SetupProblem
	Detecting, Found, PendingStart, Entering                           bool
	MigrationPromptOpen                                                bool
	AccessibilityGranted, AccessibilityGuiding, AccessibilityDismissed bool
	Progress                                                           MigrationProgress
	Report                                                             MigrationReport
}

type SetupProblem uint8

const (
	SetupOK SetupProblem = iota
	SetupDetectFailed
	SetupSourceMissing
	SetupSourceInvalid
	SetupSaveFailed
	SetupPickerFailed
	SetupUnlockFailed
	SetupMigrationFailed
	SetupEnterFailed
	SetupGuideFailed
)

type MigrationProgress struct {
	Stage            string
	Processed, Total int
}

// MigrationReport contains only the counts displayed by the migration pages.
type MigrationReport struct {
	Imported, Skipped, Verified                      int
	Failed, MissingParts, VerificationFailed         int
	ColorFailures, ColorsMissing, PreferenceFailures int
}
