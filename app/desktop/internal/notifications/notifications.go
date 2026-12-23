// Package notifications handles native notification delivery and OS settings.
package notifications

import (
	"context"
	"errors"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/internal/pairnotice"
)

// MyGoDeliverer localizes each system notification at the point of delivery.
type MyGoDeliverer struct{}

func (MyGoDeliverer) Supported() bool { return mygo.NotificationsSupported() }

func (d MyGoDeliverer) Deliver(ctx context.Context, msg notifications.Message) error {
	if !d.Supported() {
		return errors.ErrUnsupported
	}
	var title, body string
	switch msg.Category {
	case notifications.CategoryDevicePairing:
		title, body = pairnotice.Text(msg.Language, msg.PeerName, msg.Info)
	case notifications.CategoryTest:
		title = i18n.Translate(msg.Language, "通知测试")
		body = i18n.Translate(msg.Language, "系统通知已正常工作。点击可返回通知设置。")
	default:
		return errors.ErrUnsupported
	}
	return mygo.NewNotification(mygo.NotificationOptions{
		ID:    msg.ID,
		Title: title,
		Body:  body,
		Group: msg.Group,
	}).ShowContext(ctx)
}
