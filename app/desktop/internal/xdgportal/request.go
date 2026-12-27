// Package xdgportal shares the asynchronous D-Bus request protocol between
// the global shortcut and RemoteDesktop sessions. Each owns its connection.
package xdgportal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	Name             = "org.freedesktop.portal.Desktop"
	Path             = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	requestInterface = "org.freedesktop.portal.Request"
)

var ErrRequest = errors.New("portal request failed")

// Request subscribes before invocation, including portals that answer before the method returns.
func Request(
	ctx context.Context,
	conn *dbus.Conn,
	invoke func(dbus.BusObject) *dbus.Call,
	handleToken string,
) (uint32, map[string]dbus.Variant, error) {
	sender := strings.TrimPrefix(conn.Names()[0], ":")
	sender = strings.ReplaceAll(sender, ".", "_")
	expectedPath := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + handleToken)

	sigCh := make(chan *dbus.Signal, 4)
	matchOpts := []dbus.MatchOption{
		dbus.WithMatchSender(Name),
		dbus.WithMatchInterface(requestInterface),
		dbus.WithMatchMember("Response"),
	}
	if err := conn.AddMatchSignal(matchOpts...); err != nil {
		return 0, nil, ErrRequest
	}
	defer func() { _ = conn.RemoveMatchSignal(matchOpts...) }()
	conn.Signal(sigCh)
	defer conn.RemoveSignal(sigCh)

	call := invoke(conn.Object(Name, Path))
	if call.Err != nil {
		return 0, nil, ErrRequest
	}
	var actualPath dbus.ObjectPath
	if err := call.Store(&actualPath); err != nil {
		return 0, nil, ErrRequest
	}
	if actualPath == "" {
		actualPath = expectedPath
	}

	for {
		select {
		case <-ctx.Done():
			_ = conn.Object(Name, actualPath).Call(requestInterface+".Close", dbus.FlagNoReplyExpected).Err
			return 0, nil, ctx.Err()
		case sig, open := <-sigCh:
			if !open {
				return 0, nil, ErrRequest
			}
			if sig == nil || sig.Name != requestInterface+".Response" || sig.Path != actualPath || len(sig.Body) < 2 {
				continue
			}
			code, ok1 := sig.Body[0].(uint32)
			res, ok2 := sig.Body[1].(map[string]dbus.Variant)
			if !ok1 || !ok2 {
				return 0, nil, errors.New("portal: malformed response")
			}
			return code, res, nil
		}
	}
}

func Token() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return "unic_" + hex.EncodeToString(raw[:])
}
