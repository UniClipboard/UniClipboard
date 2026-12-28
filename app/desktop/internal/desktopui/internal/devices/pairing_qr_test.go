package devices

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"

	"github.com/egoist/mygo/ui"

	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/rendezvous"
)

func TestEncodePairingQRImage(t *testing.T) {
	realTicket := rendezvous.Ticket{
		Transport: rendezvous.TransportPeerSessions,
		Backend:   "builtin.tailcat",
		Device:    bytes.Repeat([]byte{0x42}, 32),
		Access:    []byte("tailcat:nodekey:abcdef0123456789abcdef0123456789@192.168.1.20:41641"),
		Token:     bytes.Repeat([]byte{0x9a}, 16),
	}.Text()

	for _, raw := range []string{
		"482-913",
		" 123456 ",
		realTicket,
		"unic-pair:AQ7xK2m9pR4vN8qL…",
	} {
		img := encodePairingQRImage(raw)
		if img == nil {
			t.Fatalf("encodePairingQRImage(%q) = nil, want QR image", raw)
		}
		b := img.Bounds()
		if b.Dx() != b.Dy() || b.Dx() < pairingQRMinPixels {
			t.Fatalf("encodePairingQRImage(%q) bounds = %v, want square >= %d", raw, b, pairingQRMinPixels)
		}
		for _, pt := range [][2]int{{0, 0}, {b.Dx() - 1, 0}, {0, b.Dy() - 1}, {b.Dx() - 1, b.Dy() - 1}} {
			c := img.NRGBAAt(pt[0], pt[1])
			if c.R != 255 || c.G != 255 || c.B != 255 || c.A != 255 {
				t.Fatalf("quiet zone corner %v = %+v, want pure white", pt, c)
			}
		}
		hasBlack := false
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] == 0 && img.Pix[i+1] == 0 && img.Pix[i+2] == 0 && img.Pix[i+3] == 255 {
				hasBlack = true
				break
			}
		}
		if !hasBlack {
			t.Fatalf("encodePairingQRImage(%q) has no dark modules", raw)
		}
	}

	oversized := "unic-pair:" + strings.Repeat("A", maxPairingQRBytes)
	for _, bad := range []string{
		"",
		"   ",
		"···-···",
		"12345",
		"https://example.com",
		"unic-pair:with space",
		oversized,
	} {
		if img := encodePairingQRImage(bad); img != nil {
			t.Fatalf("encodePairingQRImage(%q) unexpectedly produced an image", bad)
		}
	}
}

func TestPairingSheetQRCodeAndTicketModes(t *testing.T) {
	evidenceDir := os.Getenv("UNIC_PAIRING_QR_EVIDENCE_DIR")
	if evidenceDir != "" {
		if err := os.MkdirAll(evidenceDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDeviceSurface(t, theme, nil)
			tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
			if evidenceDir != "" {
				tt.SetScale(2)
			}
			save := func(name string) {
				if evidenceDir == "" {
					return
				}
				f, err := os.Create(filepath.Join(evidenceDir, name))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				if err := png.Encode(f, tt.Image()); err != nil {
					t.Fatal(err)
				}
			}

			if err := tt.Click("添加设备"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)

			// Navigate from primary Nearby Devices view to Show Pairing Code sub-view.
			if err := tt.Click("显示本机配对码"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)

			// 1. Default 6-digit code mode displays a scannable QR code for the active pairing code.
			d.settle(t, tt, func() bool { return d.pairingQR.bitmap != nil })
			qrNode, ok := tt.AccessByRole(ui.RoleImage, "配对二维码")
			if !ok {
				t.Fatal("code mode missing pairing QR image")
			}
			if qrNode.Bounds.W < pairingCodeQRSize-1 || qrNode.Bounds.H < pairingCodeQRSize-1 {
				t.Fatalf("code mode QR bounds = %+v, want >= %d", qrNode.Bounds, pairingCodeQRSize)
			}
			firstCode := d.actions.Pairing.Code
			if d.pairingQR.payload != firstCode || d.pairingQR.bitmap == nil {
				t.Fatalf("code mode QR cache = %+v, want payload %q", d.pairingQR, firstCode)
			}
			dlgCode, ok := tt.AccessByRole(ui.RoleDialog, "")
			if !ok {
				t.Fatal("missing pairing dialog in code mode")
			}
			if dlgCode.Bounds.H >= 688 {
				t.Fatalf("code mode dialog overflowed 720p viewport: H=%v", dlgCode.Bounds.H)
			}
			save(fmt.Sprintf("pairing-code-%s.png", theme))

			// 2. Refreshing the pairing code updates the cached QR payload in lockstep.
			if err := tt.Click("刷新"); err != nil {
				t.Fatal(err)
			}
			d.settle(t, tt, func() bool { return d.pairingQR.bitmap != nil })
			if d.pairingQR.payload != d.actions.Pairing.Code || d.pairingQR.bitmap == nil {
				t.Fatalf("after refresh QR cache = %+v, want payload %q", d.pairingQR, d.actions.Pairing.Code)
			}

			// 3. Switching to full ticket mode displays a larger QR code for the ticket payload.
			if err := tt.Click("跨网或命令行配对？改用完整票据 →"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)

			d.settle(t, tt, func() bool { return strings.HasPrefix(d.pairingQR.payload, "unic-pair:") })
			ticketQR, ok := tt.AccessByRole(ui.RoleImage, "配对二维码")
			if !ok {
				t.Fatal("ticket mode missing pairing QR image")
			}
			if ticketQR.Bounds.W < pairingTicketQRSize-1 || ticketQR.Bounds.H < pairingTicketQRSize-1 {
				t.Fatalf("ticket mode QR bounds = %+v, want >= %d", ticketQR.Bounds, pairingTicketQRSize)
			}
			if !strings.HasPrefix(d.pairingQR.payload, "unic-pair:") || d.pairingQR.bitmap == nil {
				t.Fatalf("ticket mode QR cache = %+v, want unic-pair: payload", d.pairingQR)
			}
			dlgTicket, ok := tt.AccessByRole(ui.RoleDialog, "")
			if !ok {
				t.Fatal("missing pairing dialog in ticket mode")
			}
			if dlgTicket.Bounds.H >= 688 {
				t.Fatalf("ticket mode dialog overflowed 720p viewport: H=%v", dlgTicket.Bounds.H)
			}
			save(fmt.Sprintf("pairing-ticket-%s.png", theme))

			// 4. Returning to code mode replaces the cached ticket secret with the 6-digit code.
			if err := tt.Click("← 返回 6 位配对码"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			d.settle(t, tt, func() bool {
				return d.actions.Pairing.Code != "" && d.pairingQR.payload == d.actions.Pairing.Code
			})
			if d.pairingQR.payload != d.actions.Pairing.Code {
				t.Fatalf("returning to code mode retained stale payload %q, want %q", d.pairingQR.payload, d.actions.Pairing.Code)
			}

			// 5. Returning to nearby and opening Connect clears the cached QR bitmap and payload.
			if err := tt.Click("附近设备"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			if d.pairingQR.bitmap != nil || d.pairingQR.payload != "" {
				t.Fatalf("returning to nearby retained QR cache: %+v", d.pairingQR)
			}
			if err := tt.Click("输入对方配对码"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			if d.pairingQR.bitmap != nil || d.pairingQR.payload != "" {
				t.Fatalf("switching to connect retained QR cache: %+v", d.pairingQR)
			}

			// 6. Re-entering invite and closing via Escape clears the cached QR bitmap and payload.
			if err := tt.Click("附近设备"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			if err := tt.Click("显示本机配对码"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			d.settle(t, tt, func() bool { return d.pairingQR.bitmap != nil })
			if d.pairingQR.bitmap == nil || d.pairingQR.payload == "" {
				t.Fatal("re-entering invite did not restore QR bitmap")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(350 * time.Millisecond)
			if d.pairingQR.bitmap != nil || d.pairingQR.payload != "" {
				t.Fatal("closing pairing sheet retained QR cache")
			}
			// Exercise the same page cleanup as a workspace change.
			d.pairingQR = pairingQRCache{payload: "unic-pair-test", bitmap: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8)))}
			d.Leave()
			if d.pairingQR.payload != "" || d.pairingQR.bitmap != nil {
				t.Fatal("leaving Devices retained QR cache")
			}
		})
	}
}

func TestPairingSheetQRLiveLifecycleAndPlaceholder(t *testing.T) {
	realTicket1 := rendezvous.Ticket{
		Transport: rendezvous.TransportPeerSessions,
		Backend:   "builtin.tailcat",
		Device:    bytes.Repeat([]byte{0x11}, 32),
		Access:    []byte("tailcat:nodekey:1111111111111111@10.0.0.2:41641"),
		Token:     bytes.Repeat([]byte{0x22}, 16),
	}.Text()
	realTicket2 := rendezvous.Ticket{
		Transport: rendezvous.TransportPeerSessions,
		Backend:   "builtin.tailcat",
		Device:    bytes.Repeat([]byte{0x11}, 32),
		Access:    []byte("tailcat:nodekey:1111111111111111@10.0.0.2:41641"),
		Token:     bytes.Repeat([]byte{0x33}, 16),
	}.Text()

	var mu sync.Mutex
	codeSeq := 0
	ticketSeq := 0

	client := api.NewClient("/nonexistent-pairing-qr.sock")
	client.WrapTransport(func(_ http.RoundTripper) http.RoundTripper {
		return invitationTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			var body any
			switch r.Method + " " + r.URL.Path {
			case "POST /v1/code":
				codeSeq++
				if codeSeq == 3 {
					return &http.Response{
						StatusCode: http.StatusServiceUnavailable,
						Body:       io.NopCloser(strings.NewReader(`{"error":{"reason":"unavailable"}}`)),
						Header:     make(http.Header),
					}, nil
				}
				code := fmt.Sprintf("%03d-%03d", 600+codeSeq, 300+codeSeq)
				body = api.Code{Code: code, ExpiresAtMs: time.Now().Add(5 * time.Minute).UnixMilli()}
			case "POST /v1/pairing-ticket":
				ticketSeq++
				tix := realTicket1
				if ticketSeq > 1 {
					tix = realTicket2
				}
				body = map[string]string{"ticket": tix}
			case "DELETE /v1/code":
				body = map[string]any{}
			default:
				body = map[string]any{}
			}
			raw, _ := json.Marshal(body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(raw)),
				Header:     make(http.Header),
			}, nil
		})
	})

	d := newDeviceSurface(t, "light", client)
	d.app.Devices.Accept(api.Status{}, false)
	d.observeReviews()
	d.actions.Pairing.CodeAttempted, d.actions.Pairing.TicketAttempted = true, true
	d.deviceTask = "invite"
	d.inviteMode = "code"
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{})
	tt.Advance(350 * time.Millisecond)

	// 1. Before any code exists, placeholder is shown and no QR image node is present.
	if _, ok := tt.AccessByRole(ui.RoleImage, "配对二维码"); ok {
		t.Fatal("empty code unexpectedly rendered a QR image")
	}
	if !tt.HasText("暂无二维码") {
		t.Fatal("empty code missing QR placeholder label")
	}
	dlgPlaceholder, _ := tt.AccessByRole(ui.RoleDialog, "")

	// The fast path must not flash a skeleton. A slow request must keep the
	// controls in place and expose neither a QR image nor a zero countdown.
	d.busy = true
	d.publish()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleStatus, "正在生成…"); ok || tt.HasText("暂无二维码") {
		t.Fatal("pending request flashed a loading or empty state")
	}
	d.showBusy = true
	d.publish()
	tt.Advance(350 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleStatus, "正在生成…"); !ok || tt.HasText("0 秒内有效，仅可使用一次。") {
		t.Fatal("slow request must show a skeleton without a countdown")
	}
	if _, ok := tt.AccessByRole(ui.RoleImage, "配对二维码"); ok {
		t.Fatal("skeleton must not expose a scannable QR code")
	}
	refresh, ok := tt.AccessByRole(ui.RoleButton, "刷新")
	if !ok || !refresh.Disabled {
		t.Fatal("refresh should stay visible and disabled during slow generation")
	}
	d.busy, d.showBusy = false, false

	// 2. Request a live pairing code; QR appears without changing the dialog height.
	d.generateInvitation(devmodel.Code)
	d.settle(t, tt, func() bool { return !d.busy })
	tt.Frame()
	if d.actions.Pairing.Code != "601-301" {
		t.Fatalf("inviteCode = %q, want 601-301", d.actions.Pairing.Code)
	}
	if _, ok := tt.AccessByRole(ui.RoleImage, "配对二维码"); !ok {
		t.Fatal("live code did not render QR image")
	}
	if d.pairingQR.payload != "601-301" {
		t.Fatalf("pairingQR payload = %q, want 601-301", d.pairingQR.payload)
	}
	if ready, ok := tt.AccessByRole(ui.RoleButton, "刷新"); !ok || ready.Bounds != refresh.Bounds || ready.Disabled {
		t.Fatal("refresh moved or stayed disabled after generation")
	}
	// Size transitions begin after the first frame. Keep exact equality
	// both during that transition and after the sheet has settled.
	for _, step := range []time.Duration{0, 16 * time.Millisecond, 350 * time.Millisecond} {
		if step > 0 {
			tt.Advance(step)
		}
		dlgReady, ok := tt.AccessByRole(ui.RoleDialog, "")
		if !ok || dlgReady.Bounds.H != dlgPlaceholder.Bounds.H {
			t.Fatalf("dialog height jumped between placeholder (%v) and QR ready (%v)", dlgPlaceholder.Bounds.H, dlgReady.Bounds.H)
		}
	}

	// 3. Switch to ticket mode and fetch the live ticket; QR switches to realTicket1.
	d.inviteMode = "ticket"
	d.actions.Pairing.TicketAttempted = false
	d.generateInvitation(devmodel.Ticket)
	d.settle(t, tt, func() bool { return !d.busy })
	tt.Advance(350 * time.Millisecond)
	if d.actions.Pairing.Ticket != realTicket1 {
		t.Fatalf("live ticket = %q, want realTicket1", d.actions.Pairing.Ticket)
	}
	if d.pairingQR.payload != realTicket1 {
		t.Fatalf("ticket QR payload = %q, want realTicket1", d.pairingQR.payload)
	}

	// 4. Refreshing code invalidates cached live.ticket so a later ticket switch fetches a fresh ticket.
	d.inviteMode = "code"
	d.generateInvitation(devmodel.Code)
	d.settle(t, tt, func() bool { return !d.busy })
	tt.Frame()
	if d.actions.Pairing.Code != "602-302" {
		t.Fatalf("refreshed inviteCode = %q, want 602-302", d.actions.Pairing.Code)
	}
	if d.actions.Pairing.Ticket != "" || d.actions.Pairing.TicketAttempted {
		t.Fatalf("newLiveCode did not clear stale ticket state: ticket=%q attempted=%v", d.actions.Pairing.Ticket, d.actions.Pairing.TicketAttempted)
	}
	if d.pairingQR.payload != "602-302" {
		t.Fatalf("refreshed QR payload = %q, want 602-302", d.pairingQR.payload)
	}

	d.actions.Pairing.Expires = time.Now().Add(-time.Second)
	d.UpdateInvitation()
	d.settle(t, tt, func() bool { return !d.busy })
	if d.invitationErr == nil {
		t.Fatal("expected automatic renewal to fail")
	}
	for range 20 {
		d.UpdateInvitation()
		if d.busy {
			t.Fatal("expired code retried automatically after a failed renewal")
		}
	}
	tt.Advance(350 * time.Millisecond)
	if d.actions.Pairing.Code != "" || !d.actions.Pairing.Expires.IsZero() || d.pairingQR.bitmap != nil {
		t.Fatal("failed renewal kept an expired code or its wake deadline")
	}
	if retry, ok := tt.AccessByRole(ui.RoleButton, "刷新"); !ok || retry.Disabled || retry.Bounds != refresh.Bounds {
		t.Fatal("manual retry moved or became unavailable after failed renewal")
	}
	if outDir := os.Getenv("UNIC_PAIRING_QR_EVIDENCE_DIR"); outDir != "" {
		proof.SavePNG(t, filepath.Join(outDir, "renewal-unavailable.png"), tt.Image())
	}
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	d.settle(t, tt, func() bool { return !d.busy })
	if d.invitationErr != nil {
		t.Fatal("manual renewal failed")
	}
	tt.Frame()
	if d.actions.Pairing.Code != "604-304" || d.pairingQR.bitmap == nil {
		t.Fatal("manual retry did not restore the pairing code in one request")
	}

	// 5. Entering inline pending approval immediately clears the QR bitmap and secret payload.
	d.app.Devices.Accept(api.Status{Pending: []api.PendingPeer{{
		ID: "peer-new", Name: "iPhone", Revision: 1, ByCode: true,
		Fingerprint: "4A8C 2E91 7B30 D6F5 08B1 E49A 53C2 7F6D",
		Paths:       []engineapi.DeviceBinding{{ID: "bp1", InstanceID: "builtin.tailcat", State: "pending", Revision: 1}},
	}}}, false)
	d.observeReviews()
	d.publish()
	tt.Frame()
	if d.pairingQR.bitmap != nil || d.pairingQR.payload != "" {
		t.Fatalf("inline approval did not clear QR cache: %+v", d.pairingQR)
	}
}

type invitationTransport func(*http.Request) (*http.Response, error)

func (f invitationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
