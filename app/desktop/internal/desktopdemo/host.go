package desktopdemo

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/announcements"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/demoapi"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/cloudauth"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type demoHost struct {
	ctx              context.Context
	client           *api.Client
	server           *demoapi.Server
	layout, selected string
}

func newDemoHost(ctx context.Context, opt demoOptions) (*demoHost, error) {
	data, err := loadSeed(opt.seedPath, opt.theme)
	if err != nil {
		return nil, err
	}
	quickMode := ""
	if opt.page == "quick-panel" {
		quickMode = opt.quickState
	}
	failedTransfer := opt.page == "transfer-failure"
	if failedTransfer {
		data.Status.Pending = nil
	}
	server := demoapi.New(data, quickMode)
	if quickMode == "" {
		server.SeedDemoTransfers(failedTransfer)
	}
	return &demoHost{
		ctx: ctx, client: api.NewClientWithHandler(server), server: server,
		layout: data.Layout, selected: data.Selected,
	}, nil
}

func (d *demoHost) desktop(page string) *desktopui.Desktop {
	if page == "transfer-failure" {
		page = "history"
	}
	screen := desktopui.NewDesktopWithAudit(d.ctx, d.client, true)
	screen.SetInitialWorkspace(page, d.layout, d.selected)
	screen.SetPreferredLanguages([]string{"zh-CN"})
	screen.SetOpenExternal(func(string) error { return errOffline })
	screen.SetTextClipboard(func(text string) error {
		return d.client.SetClipboard(d.ctx, api.SetClipboard{Text: &text})
	})
	screen.SetAnnouncementFetcher(func(context.Context, string, string, string) ([]announcements.Announcement, error) {
		return nil, nil
	})
	screen.SetSponsorFetcher(func(context.Context) ([]desktopui.Sponsor, error) {
		return []desktopui.Sponsor{{ID: "demo-sponsor", Name: "Preview Sponsor", Tier: "Pro"}}, nil
	})
	screen.SetCloudAccount(cloudSession(), &http.Client{Transport: offlineTransport{}}, demoLogin, demoUsage)
	d.bindUpdater(screen)
	return screen
}

func (d *demoHost) bindUpdater(screen *desktopui.Desktop) {
	read := func() desktopui.UpdateStatus {
		status, _ := d.client.DesktopUpdateStatus(d.ctx)
		return desktopui.UpdateStatus{
			Supported: true, Owner: "direct",
			AutoCheckUpdate: status.AutoCheckUpdate, AutoDownloadUpdate: status.AutoDownloadUpdate,
			AvailableVersion: status.AvailableVersion,
		}
	}
	screen.SetUpdater(read, func() {
		_, err := d.client.CheckDesktopUpdate(d.ctx, api.DesktopUpdateRequest{})
		screen.CompleteUpdateCheck("direct", true, err)
	}, func(check, download *bool) {
		_, _ = d.client.SetDesktopUpdatePreferences(d.ctx, api.DesktopUpdatePreferences{
			AutoCheckUpdate: check, AutoDownloadUpdate: download,
		})
	})
}

func (d *demoHost) panel(root func(string)) *desktopui.ProcessPanel {
	return desktopui.NewProcessPanelWithPlatform(d.ctx, d.client, panelClipboard{}, func() config.Config {
		state, err := d.client.Config(d.ctx)
		if err == nil {
			return state.Config
		}
		return config.Default()
	}, root, panelPlatform{})
}

var errOffline = errors.New("external actions are unavailable in the offline demo")

type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, errOffline }

func cloudSession() cloudauth.Session {
	now := time.Now()
	return cloudauth.Session{
		CloudURL: "https://preview.example.invalid", RefreshToken: "synthetic-session", User: cloudauth.User{FirstName: "Preview Account"},
		SignedInAtMs: now.UnixMilli(),
		DeviceCredential: &cloudauth.DeviceCredential{
			ID: "preview-device", Credential: "synthetic-credential", RelayURL: "https://preview.example.invalid",
			ExpiresAtMs: now.Add(24 * time.Hour).UnixMilli(), MaxTransferBytes: 100 << 20,
		},
	}
}

func demoLogin(context.Context, cloudauth.LoginOptions) (cloudauth.Session, error) {
	return cloudSession(), nil
}

func demoUsage(_ context.Context, session cloudauth.Session) (cloudauth.RelayUsage, cloudauth.Session, error) {
	return cloudauth.RelayUsage{
		Tier: "pro", QuotaBytes: 2 << 30, UsedBytes: 768 << 20, MaxTransferBytes: 100 << 20,
		PeriodEnd: time.Now().AddDate(0, 0, 14).Format(time.RFC3339),
	}, session, nil
}

type panelClipboard struct{}

func (panelClipboard) Apply(ctx context.Context, client *api.Client, id string, _ bool) (string, error) {
	err := client.UseHistory(ctx, id)
	return id, err
}
func (p panelClipboard) ApplyLocalOnly(ctx context.Context, client *api.Client, id string, plain bool) (string, error) {
	return p.Apply(ctx, client, id, plain)
}
func (panelClipboard) Matches(string) bool { return false }

type panelPlatform struct{}

func (panelPlatform) Capture() (quickpanel.Target, error) {
	return quickpanel.Target{}, quickpanel.ErrTarget
}
func (panelPlatform) Check(quickpanel.Target) error         { return quickpanel.ErrTarget }
func (panelPlatform) Activate(quickpanel.Target) error      { return quickpanel.ErrTarget }
func (panelPlatform) Ready(quickpanel.Target) (bool, error) { return false, quickpanel.ErrTarget }
func (panelPlatform) Paste(quickpanel.Target) error         { return quickpanel.ErrTarget }
func (panelPlatform) OwnsForeground() bool                  { return false }
