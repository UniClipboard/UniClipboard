package devices

import (
	"regexp"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
)

type InputKind uint8

const (
	Invalid InputKind = iota
	TemporaryLabel
	Code
	Ticket
)

var (
	temporaryLabel = regexp.MustCompile(`^\d{4}$`)
	pairCode       = regexp.MustCompile(`^\d{3}-?\d{3}$`)
	pairTicket     = regexp.MustCompile(`^unic-pair:\S+$`)
)

func Classify(text string) InputKind {
	text = strings.TrimSpace(text)
	switch {
	case pairCode.MatchString(text):
		return Code
	case pairTicket.MatchString(text):
		return Ticket
	case temporaryLabel.MatchString(text):
		return TemporaryLabel
	}
	return Invalid
}

type Join struct{ ID, Fingerprint string }

func Scope(cross bool) desktopmodel.PairingChoice {
	if cross {
		return desktopmodel.AllowBoth
	}
	return desktopmodel.AllowLAN
}
