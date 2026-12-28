// Package notifications handles native notification text and OS settings.
package notifications

import (
	"errors"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/internal/pairnotice"
)

// Message contains the localized text and grouping delivered to the OS.
type Message struct {
	ID, Title, Body, Group string
}

func Localize(msg notifications.Message) (Message, error) {
	var title, body string
	switch msg.Category {
	case notifications.CategoryDevicePairing:
		title, body = pairnotice.Text(msg.Language, msg.PeerName, msg.Info)
	case notifications.CategoryTest:
		title = i18n.Translate(msg.Language, "通知测试")
		body = i18n.Translate(msg.Language, "系统通知已正常工作。点击可返回通知设置。")
	default:
		return Message{}, errors.ErrUnsupported
	}
	return Message{
		ID:    msg.ID,
		Title: title,
		Body:  body,
		Group: msg.Group,
	}, nil
}
