package desktopui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

const (
	sponsorChannelURL   = "https://afdian.com/a/mkdir700"
	githubRepositoryURL = "https://github.com/UniClipboard/UniClipboard"
	websiteURL          = "https://uniclipboard.app"
	privacyPolicyURL    = "https://github.com/UniClipboard/UniClipboard"
	termsOfServiceURL   = "https://github.com/UniClipboard/UniClipboard"
	aboutMaintainersURL = "https://github.com/UniClipboard/UniClipboard/blob/main/ABOUT.md"
	releaseDownloadURL  = "https://uniclipboard.app/download"
)

// sponsorInitials returns a deterministic 1-2 character monogram for sponsors without an avatar.
func sponsorInitials(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "?"
	}
	ascii := true
	for _, r := range trimmed {
		if r >= 128 {
			ascii = false
			break
		}
	}
	if ascii {
		parts := strings.Fields(trimmed)
		if len(parts) >= 2 {
			return strings.ToUpper(parts[0][:1] + parts[1][:1])
		}
		if len(trimmed) >= 2 {
			return strings.ToUpper(trimmed[:2])
		}
		return strings.ToUpper(trimmed)
	}
	r, _ := utf8.DecodeRuneInString(trimmed)
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}

// Decode off the owner thread. Only the accepted result can install an
// image into the window's rendering cache.
func (d *viewState) decodeAvatar(id string, raw []byte) func() {
	img, err := ui.DecodeImage(raw)
	if err != nil || img == nil {
		return nil
	}
	return func() {
		if d.about.sponsorAvatars == nil {
			d.about.sponsorAvatars = map[string]ui.ImageSource{}
		}
		d.about.sponsorAvatars[id] = img
	}
}
