//go:build !windows

package quickpanel

func (*OpeningKeys) Watch([]OpeningShortcut) (func(), error) { return nil, ErrUnsupported }

func openingForeground() uintptr { return 0 }
