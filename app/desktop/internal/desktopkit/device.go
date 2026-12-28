package desktopkit

import (
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func DeviceCategoryIcon(kind engineapi.DeviceKind) IconName {
	switch kind {
	case engineapi.DeviceKindComputer:
		return IconDesktop
	case engineapi.DeviceKindPhone:
		return IconPhone
	case engineapi.DeviceKindTablet:
		return IconTablet
	default:
		return IconUnknown
	}
}

func DeviceOSIcon(osKind engineapi.DeviceOS) IconName {
	switch osKind {
	case engineapi.DeviceOSWindows:
		return IconOSWindows
	case engineapi.DeviceOSMacOS:
		return IconOSMacOS
	case engineapi.DeviceOSLinux:
		return IconOSLinux
	case engineapi.DeviceOSiOS:
		return IconOSiOS
	case engineapi.DeviceOSAndroid:
		return IconOSAndroid
	default:
		return IconUnknown
	}
}

func DeviceCategoryLabel(tr func(string) string, kind engineapi.DeviceKind) string {
	switch kind {
	case engineapi.DeviceKindComputer:
		return tr("电脑")
	case engineapi.DeviceKindPhone:
		return tr("手机")
	case engineapi.DeviceKindTablet:
		return tr("平板")
	default:
		return tr("未知设备")
	}
}

func DeviceOSLabel(tr func(string) string, osKind engineapi.DeviceOS) string {
	switch osKind {
	case engineapi.DeviceOSWindows:
		return "Windows"
	case engineapi.DeviceOSMacOS:
		return "macOS"
	case engineapi.DeviceOSLinux:
		return "Linux"
	case engineapi.DeviceOSiOS:
		return "iOS"
	case engineapi.DeviceOSAndroid:
		return "Android"
	default:
		return tr("未知系统")
	}
}
