package dropui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

// Keep the display traits for the lifetime of this window. Pairing and
// verification still use the full fingerprint artwork in desktopkit.
func (v *View) features(fp string) (fingerprint.CatFeatures, bool) {
	if f, ok := v.avatars[fp]; ok {
		return f, true
	}
	f, err := fingerprint.CatFeaturesFromFingerprint(fp)
	if err != nil {
		return f, false
	}
	if v.avatars == nil {
		v.avatars = make(map[string]fingerprint.CatFeatures)
	}
	v.avatars[fp] = f
	return f, true
}

// Portraits use a 64 DIP canvas with six DIPs of clearance for the ring.
func portrait(p *ui.Painter, r ui.Rect, f fingerprint.CatFeatures) {
	palette := [...]struct{ sky, fur, mark string }{
		{"#BED5F4", "#303647", "#24283B"},
		{"#FFE4B2", "#FFB35E", "#E47834"},
		{"#B8E6DA", "#FFFAF0", "#364053"},
		{"#FFD7C1", "#FFFAF1", "#424150"},
		{"#DAD7F8", "#ADB2C9", "#696D89"},
		{"#B6DFEC", "#FFE6BD", "#F2B473"},
		{"#FAD6A3", "#3B3546", "#D8814B"},
		{"#D9DEC1", "#FFECCF", "#776356"},
	}[f.Coat]
	sky, fur, mark := s.Hex(palette.sky), s.Hex(palette.fur), s.Hex(palette.mark)
	white := s.Hex("#FFFFFF")
	p.Transform(ui.Translation(r.X+6, r.Y+6), func() {
		var disk ui.Path
		disk.Circle(32, 32, 32)
		p.FillPathGradient(&disk, ui.LinearGradient{From: sky.MixOklab(white, .3), To: sky, Angle: 180})
		p.ClipPath(&disk, func() {
			var shoulders ui.Path
			shoulders.MoveTo(12, 66).QuadTo(16, 44, 32, 44).QuadTo(48, 44, 52, 66).Close()
			p.FillPath(&shoulders, fur.MixOklab(mark, .2))
			var face ui.Path
			tip := float32(9)
			if f.Ears == 1 || f.Ears == 2 {
				tip = 14
			}
			face.MoveTo(8, 31).QuadTo(6, tip-4, 12, tip).LineTo(24, 18).QuadTo(32, 16, 40, 18).
				LineTo(52, tip).QuadTo(58, tip-4, 56, 31).
				CubeTo(64, 52, 48, 56, 32, 56).CubeTo(16, 56, 0, 52, 8, 31).Close()
			p.FillPathGradient(&face, ui.LinearGradient{From: fur, To: fur.MixOklab(white, .12), Angle: 180})
			p.ClipPath(&face, func() {
				switch f.Coat {
				case 1, 4:
					for _, x := range []float32{24, 32, 40} {
						var stripe ui.Path
						stripe.MoveTo(x-2.5, 15).QuadTo(x, 36, x+2.5, 15).Close()
						p.FillPath(&stripe, mark)
					}
				case 2, 3, 6, 7:
					var patch ui.Path
					patch.Circle(12, 14, 19)
					p.FillPath(&patch, mark)
					patch = ui.Path{}
					patch.Circle(54, 10, 20)
					if f.Coat == 3 {
						mark = s.Hex("#F6A34E")
					}
					p.FillPath(&patch, mark)
				}
			})
			for _, x := range []float32{14, 50} {
				var ear ui.Path
				ear.MoveTo(x-3, 25).LineTo(x-2, tip+5).LineTo(x+5, 22).Close()
				p.FillPath(&ear, s.Hex("#F18D89").Alpha(.76))
			}
			collar(p, f.Accessory)
			expression(p, f)
		})
	})
}

func collar(p *ui.Painter, accessory uint8) {
	var band, detail ui.Path
	switch accessory {
	case 1:
		band.MoveTo(18, 54).QuadTo(32, 59, 46, 54)
		p.StrokePath(&band, 2, s.Hex("#CE5542"))
		detail.Circle(32, 59, 3)
		p.FillPath(&detail, s.Hex("#FFBF40"))
	case 2:
		band.MoveTo(17, 53).QuadTo(32, 58, 47, 53).LineTo(48, 58).QuadTo(32, 63, 16, 58).Close()
		p.FillPath(&band, s.Hex("#3587A9"))
	case 3:
		detail.MoveTo(24, 53).LineTo(40, 61).LineTo(40, 53).LineTo(24, 61).Close()
		p.FillPath(&detail, s.Hex("#E45E60"))
	}
}

func expression(p *ui.Painter, f fingerprint.CatFeatures) {
	ink := s.Hex("#242338")
	if f.Coat == 0 || f.Coat == 6 {
		ink = s.Hex("#FFE8AD")
	}
	for i, x := range []float32{21, 43} {
		var eye ui.Path
		if f.Eyes == 1 {
			eye.MoveTo(x-2, 36).LineTo(x+2, 36)
			p.StrokePath(eye.Cap(ui.RoundCap), 2, ink)
		} else if f.Eyes == 2 || f.Eyes == 3 && i == 1 {
			eye.MoveTo(x-3, 37).QuadTo(x, 33, x+3, 37)
			p.StrokePath(eye.Cap(ui.RoundCap), 2, ink)
		} else {
			eye.Circle(x, 36, 2.8)
			p.FillPath(&eye, ink)
			var light ui.Path
			light.Circle(x+.8, 35, 1)
			p.FillPath(&light, s.Hex("#FFFFFF"))
		}
	}
	var cheek, nose, mouth ui.Path
	cheek.Circle(15, 41, 2.6).Circle(49, 41, 2.6)
	p.FillPath(&cheek, s.Hex("#FF8E89").Alpha(.55))
	if f.Mouth == 1 || f.Mouth == 2 {
		mouth.MoveTo(29, 42).QuadTo(32, 52, 35, 42).Close()
		p.FillPath(&mouth, ink)
		mouth = ui.Path{}
	}
	if f.Mouth == 3 {
		mouth.MoveTo(29, 43).LineTo(35, 43)
	} else {
		mouth.MoveTo(26, 41).QuadTo(29, 45, 32, 41).QuadTo(35, 45, 38, 41)
	}
	p.StrokePath(mouth.Cap(ui.RoundCap).Join(ui.RoundJoin), 1.6, ink)
	nose.MoveTo(30, 38).QuadTo(32, 37, 34, 38).QuadTo(32, 43, 30, 38).Close()
	p.FillPath(&nose, ink)
}
