//go:build !unic_split

package desktopprocess

// Paired requires verified role ownership by the installed launcher and companion.
const Paired = false

func roleOwner(info Info) (Info, error)             { return info, nil }
func verifyInstalledPeer(*Info, string, bool) error { return ErrUnavailable }
