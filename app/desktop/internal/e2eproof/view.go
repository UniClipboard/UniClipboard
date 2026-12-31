package e2eproof

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func WaitView(t *testing.T, view *ui.Tester, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		view.Frame()
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fixture view did not settle: %v", view.Texts())
}

func SavePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func SolidPNG(t *testing.T, w, h int, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, fill)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func HasPixelColor(img *image.RGBA, target color.RGBA, tolerance int) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(target.R)
			dg := int(c.G) - int(target.G)
			db := int(c.B) - int(target.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr <= tolerance && dg <= tolerance && db <= tolerance {
				return true
			}
		}
	}
	return false
}

// AccessByID indexes one AccessAll snapshot. ParentID is a node ID, with
// zero reserved for roots, so a lookup of a root's parent returns nil.
func AccessByID(nodes []ui.AccessInfo) map[uint64]*ui.AccessInfo {
	byID := make(map[uint64]*ui.AccessInfo, len(nodes))
	for i := range nodes {
		byID[nodes[i].ID] = &nodes[i]
	}
	return byID
}

func PopupEntries(tt *ui.Tester) []ui.AccessInfo {
	all := tt.AccessAll()
	byID := AccessByID(all)
	var items []ui.AccessInfo
	for _, node := range all {
		if node.Offscreen || node.Name == "" {
			continue
		}
		switch node.Role {
		case ui.RoleMenuItem, ui.RoleMenuItemCheckBox, ui.RoleMenuItemRadio:
			items = append(items, node)
		case ui.RoleListItem:
			if !node.Selectable {
				continue
			}
			// SelectBase exposes a top-level list and the dock places its
			// options inside the toolbar or picker sheet.
			for owner := byID[node.ParentID]; owner != nil; owner = byID[owner.ParentID] {
				listPopup := owner.Role == ui.RoleList && owner.ParentID == 0 && owner.Selectable
				if owner.Role == ui.RolePopup || owner.Role == ui.RoleToolbar || listPopup {
					items = append(items, node)
					break
				}
			}
		}
	}
	return items
}
