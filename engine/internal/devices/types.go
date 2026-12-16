package devices

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
)

func NormalizeDeviceInfo(info api.DeviceInfo) api.DeviceInfo {
	switch info.Kind {
	case api.DeviceKindComputer, api.DeviceKindPhone, api.DeviceKindTablet, api.DeviceKindUnknown:
	default:
		info.Kind = api.DeviceKindUnknown
	}
	switch info.OS {
	case api.DeviceOSWindows, api.DeviceOSMacOS, api.DeviceOSLinux, api.DeviceOSiOS, api.DeviceOSAndroid, api.DeviceOSUnknown:
	default:
		info.OS = api.DeviceOSUnknown
	}
	return info
}

var deviceIDRe = regexp.MustCompile(`^[a-z2-7]{26}$`)

func ValidDeviceID(s string) bool { return deviceIDRe.MatchString(s) }

func ValidDeviceName(s string) bool {
	if len(s) > 64 || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func NormFingerprint(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

func StoreError(err error) *fault.Error {
	switch {
	case errors.Is(err, store.ErrDeviceNotFound), errors.Is(err, store.ErrBindingNotFound):
		return fault.New(api.CodeNotFound, "no such device or binding")
	case errors.Is(err, store.ErrDeviceConflict), errors.Is(err, store.ErrBindingConflict):
		return fault.New(api.CodeConflict, "the device changed; reload it")
	case errors.Is(err, store.ErrIdentityConflict):
		return fault.New(api.CodeIdentityMismatch, "the device identity conflicts with a registered one")
	}
	return fault.Retryable(fault.New(api.CodeUnavailable, "the device database failed"))
}

func ChannelStoreError(err error) *fault.Error {
	switch {
	case errors.Is(err, store.ErrChannelNotFound):
		return fault.New(api.CodeNotFound, "no such channel")
	case errors.Is(err, store.ErrChannelConflict):
		return fault.New(api.CodeConflict, "the channel changed; reload it")
	}
	return fault.Retryable(fault.New(api.CodeUnavailable, "the channel database failed"))
}
