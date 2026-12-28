package desktopmodel

// Folder is the display model of a folder entry. Snapshots include the tree. References list direct children.
type Folder struct {
	Names     []string
	Reference bool
	Files     int
	Dirs      int
	Bytes     int64
	Rows      []FolderRow
	Truncated bool
	ListError bool // the live folder could not be read
}
type FolderRow struct {
	Depth int
	Name  string
	Dir   bool
	Size  int64
}
