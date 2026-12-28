package settings

import (
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/storage"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type pageFixture struct {
	*Page
	config    *settings.Session
	devices   devices.Session
	account   *cloud.Session
	results   chan func()
	busy      bool
	busySince time.Time
}

func fixturePage(t *testing.T, cfg config.State, account *cloud.Session) *pageFixture {
	t.Helper()
	if account == nil {
		account = &cloud.Session{}
	}
	f := &pageFixture{config: settings.New(cfg), account: account, results: make(chan func(), 8)}
	account.Current = f.config.Current
	c := account.Bind()
	f.Page = New(Sessions{Policy: f.config, Cloud: &c, Diagnostics: (&settings.DiagnosticSession{}).Bind(),
		Storage: (&storage.Session{}).Bind(), Notifications: (&notifications.PermissionSession{}).Bind(),
		Permission: form.ShortcutPermission{ShortcutStatus: &form.ShortcutStatus{}},
	}, Host{
		Native: &Native{}, Context: t.Context(), Translate: func(v string) string { return v }, Language: func() string { return "zh-CN" },
		Busy: func() bool { return f.busy }, ShowBusy: func() bool {
			return f.busy && (f.busySince.IsZero() || time.Since(f.busySince) >= desktopkit.LazyLoadDelay)
		},
		Active: func() bool { return true }, Loaded: func() bool { return true }, FramePending: func(bool) bool { return false },
		Post: func(fn func()) { f.results <- fn }, ScheduleWake: func() {}, Peers: f.devices.Peers, Toasts: &desktopkit.ToastStore{},
		Publish: func() { f.Publish() }, ReadDialogs: func() uint64 { return f.revision.Signal().Get() },
		DismissConfirmation: func() {}, Edit: func(_ form.Edit, _ func()) {
			if !f.busy {
				t.Fatal("unexpected settings submission")
			}
		},
	})
	return f
}
