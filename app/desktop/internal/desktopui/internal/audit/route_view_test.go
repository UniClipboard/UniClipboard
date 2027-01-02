package audit

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/engine/api"
)

func TestAuditRelayRoute(t *testing.T) {
	for _, lang := range []string{"zh-CN", "ru", "de", "en", "pt-BR", "ja"} {
		tr := func(s string) string { return i18n.Translate(lang, s) }
		d := &Page{host: Host{
			Translate:   tr,
			ChannelName: func(string) string { return tr("局域网直连") },
			SourceName:  func(string) string { return "Phone" },
		}}
		att := api.AuditAttempt{AttemptID: "example", Trigger: "explicit", Targets: []api.AuditTarget{{
			TargetID: "phone", BackendID: api.LANInstance, TargetKind: "device",
			Status: "sent", ReceiptStage: "relay_stored", RelayOutcome: "relay_stored", ReasonCode: "relay_unconfirmed",
		}}}
		steps := []api.AuditStep{{AttemptID: att.AttemptID, Type: "sync.target_route", ReasonCode: "timeout", Meta: &api.AuditStepMeta{BackendID: api.LANInstance, TargetID: "phone", Route: "relay"}}}
		tt := ui.NewTester(func() {
			k := desktopkit.For(false)
			k.Apply()
			d.renderAuditAttemptBox(k, NewPalette(k), att, steps)
		}, 360, 220)
		if tt.HasText(tr("局域网直连")) || !tt.HasText(tr("已切换到中转")) || !tt.HasText(tr("局域网探测超时")) {
			t.Errorf("%s: %v", lang, tt.Texts())
		}
		if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
			designspec.SaveShot(t, dir, lang+"-audit.png", tt.Image())
		}
		tt.Close()
	}
}
