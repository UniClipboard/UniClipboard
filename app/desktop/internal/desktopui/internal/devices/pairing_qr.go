package devices

import (
	"image"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
)

const (
	pairingQRMinPixels   = 512
	maxPairingQRBytes    = 2953 // QR version 40 byte capacity at Low recovery level.
	pairingCodeQRSize    = 126
	pairingCodeQRPadding = 3
	pairingTicketQRSize  = 152
	pairingTicketQRPad   = 3
)

// pairingQRCache caches the current invitation QR bitmap for the exact secret
// payload currently displayed, avoiding per-frame re-encoding while ensuring
// close/cancel/expiry drops both the bitmap and the payload string.
type pairingQRCache struct {
	payload string
	bitmap  *ui.Bitmap
}

// encodePairingQRImage encodes a 6-digit pairing code or a unic-pair: ticket
// into a local, crisp integer-scaled QR image suitable for mobile scanning.
// Non-pairing strings and oversized payloads return nil.
func encodePairingQRImage(raw string) *image.NRGBA {
	s := strings.TrimSpace(raw)
	switch devices.Classify(s) {
	case devices.Code:
		return desktopkit.EncodeQRMatrixImage(s, qrcode.Medium, pairingQRMinPixels)
	case devices.Ticket:
		if len(s) > maxPairingQRBytes {
			return nil
		}
		return desktopkit.EncodeQRMatrixImage(s, qrcode.Low, pairingQRMinPixels)
	default:
		return nil
	}
}

func (d *Page) pairingQRBitmap(raw string) *ui.Bitmap {
	s := strings.TrimSpace(raw)
	if s == "" {
		d.clearPairingQR()
		return nil
	}
	if d.pairingQR.payload == s && d.pairingQR.bitmap != nil {
		return d.pairingQR.bitmap
	}
	img := encodePairingQRImage(s)
	if img == nil {
		d.clearPairingQR()
		return nil
	}
	bm := ui.NewBitmap(img)
	d.pairingQR = pairingQRCache{payload: s, bitmap: bm}
	return bm
}

func (d *Page) clearPairingQR() {
	d.pairingQR = pairingQRCache{}
}
