package desktopui

import (
	"embed"
	"encoding/json"
	"hash/fnv"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/lucasb-eyer/go-colorful"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

//go:embed device_map_art/*.svg
var mapArtAssets embed.FS

//go:embed device_map_art/wallpapers.svg
var mapArtWallpapers string

var mapArtShapes = []struct{ id, label string }{
	{"pc", "台式电脑"}, {"laptop", "笔记本"}, {"phone", "手机"},
	{"tablet", "平板"}, {"mini", "迷你主机"}, {"generic", "通用设备"},
}

type mapArtTone struct {
	id, label, swatch string
	hue               float64
}

var mapArtTones = []mapArtTone{
	{"silver", "银白", "#c7cfdd", 211},
	{"slate", "石墨灰", "#525e74", 213},
	{"blue", "海蓝", "#427bee", 219},
	{"mint", "薄荷绿", "#29b999", 164},
	{"violet", "紫丁香", "#956cf1", 265},
	{"rose", "珊瑚粉", "#fa8296", 346},
	{"orange", "日落橙", "#fa9a40", 29},
}

// A look only changes this desktop's illustration, never the advertised DeviceInfo.
type mapArtLook struct {
	Shape string `json:"shape"`
	Tone  string `json:"tone"`
}

type mapArtImage struct {
	mapArtLook
	wallpaper string
}

type deviceMapArtState struct {
	images map[mapArtImage]*ui.SVG
	path   string
	saved  map[string]mapArtLook
	draft  map[string]mapArtLook
	target string
}

func autoMapArt(id string, kind engineapi.DeviceKind) mapArtLook {
	shape := "generic"
	switch kind {
	case engineapi.DeviceKindComputer:
		shape = "pc"
	case engineapi.DeviceKindPhone:
		shape = "phone"
	case engineapi.DeviceKindTablet:
		shape = "tablet"
	}
	// Keep a device's color stable through renames, status updates and reordering.
	tone := "blue"
	if id != "local" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(id))
		tone = mapArtTones[h.Sum32()%uint32(len(mapArtTones))].id
	}
	return mapArtLook{shape, tone}
}

func (l mapArtLook) shapeLabel() string {
	for _, shape := range mapArtShapes {
		if shape.id == l.Shape {
			return shape.label
		}
	}
	return ""
}

func (l mapArtLook) tone() mapArtTone {
	for _, tone := range mapArtTones {
		if tone.id == l.Tone {
			return tone
		}
	}
	return mapArtTone{}
}

func (l mapArtLook) valid() bool {
	return l.shapeLabel() != "" && l.tone().id != ""
}

// Load once per profile. The demo and previews keep their overrides in memory.
func (d *viewState) loadMapArt() {
	a := &d.mapArt
	var path string
	if d.live != nil && filepath.IsAbs(d.live.config.Path) {
		path = filepath.Join(filepath.Dir(d.live.config.Path), "desktop-device-appearance.json")
	}
	if a.saved != nil && a.path == path {
		return
	}
	a.path, a.target, a.draft = path, "", nil
	a.saved = make(map[string]mapArtLook)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	var stored map[string]mapArtLook
	if err != nil || json.Unmarshal(raw, &stored) != nil {
		return
	}
	for id, look := range stored {
		if id != "" && look.valid() {
			a.saved[id] = look
		}
	}
}

func (a *deviceMapArtState) save() error {
	if a.path != "" {
		file, err := os.CreateTemp(filepath.Dir(a.path), ".device-appearance-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(file.Name()) }()
		err = json.NewEncoder(file).Encode(a.draft)
		if closeErr := file.Close(); err != nil {
			return err
		} else if closeErr != nil {
			return closeErr
		}
		if err := os.Rename(file.Name(), a.path); err != nil {
			return err
		}
	}
	a.saved = maps.Clone(a.draft)
	return nil
}

func (d *viewState) openMapAppearance(id string) {
	if d.deviceByID(id) == nil {
		return
	}
	d.loadMapArt()
	d.mapArt.target = id
	d.mapArt.draft = maps.Clone(d.mapArt.saved)
	d.publishView()
}

// All templates use blue gradients. Rotate those hues together while leaving
// shadows, specular highlights and translucent edges intact.
var mapArtColor = regexp.MustCompile(`#[a-fA-F0-9]{6}"`)

func (t mapArtTone) recolor(value string) string {
	c, err := colorful.Hex(value[:7])
	if err != nil {
		return value
	}
	h, s, l := c.Hsl()
	if l < .13 || l > .986 {
		return value
	}
	metal := max(c.R, c.G, c.B)-min(c.R, c.G, c.B) < .087
	if metal {
		h, s = t.hue, .26
	} else {
		h = math.Mod(t.hue+(h-220)*.64+360, 360)
	}
	switch t.id {
	case "silver":
		if metal {
			return value
		}
		s, l = s*.27, .23+.77*l
	case "slate":
		if metal {
			s, l = .1, l*.69
		} else {
			s, l = s*.27, l*.82
		}
	default:
		if metal && l > .42 {
			l *= .96
		}
	}
	return colorful.Hsl(h, s, l).Hex() + `"`
}

func (l mapArtLook) wallpaper(platform engineapi.DeviceOS) string {
	switch l.Shape {
	case "generic", "mini", "channel":
		return ""
	}
	switch platform {
	case engineapi.DeviceOSLinux:
		return "mountains"
	case engineapi.DeviceOSAndroid:
		return "bubbles"
	case engineapi.DeviceOSMacOS:
		return "waves"
	case engineapi.DeviceOSiOS:
		if l.Shape == "pc" || l.Shape == "laptop" {
			return "waves"
		}
	}
	return ""
}

// Cache by artwork only. Device count, name and zoom do not affect the cache.
func (a *deviceMapArtState) image(look mapArtLook, platform engineapi.DeviceOS) *ui.SVG {
	key := mapArtImage{look, look.wallpaper(platform)}
	if cached := a.images[key]; cached != nil {
		return cached
	}
	raw, err := mapArtAssets.ReadFile("device_map_art/" + look.Shape + ".svg")
	if err != nil {
		panic(err)
	}
	if key.wallpaper != "" {
		screen := strings.Replace(mapArtWallpapers, "#waves", "#"+key.wallpaper, 1)
		raw = []byte(strings.Replace(string(raw), "<!--wallpaper-->", screen, 1))
	}
	if tone := look.tone(); tone.id != "" {
		raw = []byte(mapArtColor.ReplaceAllStringFunc(string(raw), tone.recolor))
	}
	if a.images == nil {
		a.images = make(map[mapArtImage]*ui.SVG)
	}
	a.images[key] = ui.MustParseSVG(raw)
	return a.images[key]
}

func (d *viewState) mapDeviceArt(_ desktopkit.Kit, v device, w, h float32) {
	d.loadMapArt()
	kind, platform := deviceCategoryAndOS(v)
	id, fallback := v.id, autoMapArt(v.id, kind)
	ui.Image(func() ui.ImageSource {
		d.viewRevision().Get()
		look, ok := d.mapArt.saved[id]
		if !ok {
			look = fallback
		}
		return d.mapArt.image(look, platform)
	}).Style(style.Width(w), style.Height(h), style.NoShrink(true)).AccessHidden(true)
}

func (d *viewState) mapChannelArt(_ desktopkit.Kit, w, h float32) {
	ui.Image(d.mapArt.image(mapArtLook{Shape: "channel"}, engineapi.DeviceOSUnknown)).
		Style(style.Width(w), style.Height(h), style.NoShrink(true)).AccessHidden(true)
}
