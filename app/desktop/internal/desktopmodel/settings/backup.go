package settings

const MaxSettingsBackupBytes = 256 << 10

type Backup struct {
	Export  func() ([]byte, error)
	Preview func([]byte) (*BackupPreview, error)
}

type BackupChange struct{ Key, Before, After string }
type BackupPreview struct {
	Changes []BackupChange
	Confirm func() (Edit, error)
}
