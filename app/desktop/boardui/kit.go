package boardui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Kit selects a color scheme. It never stores mutable control state.
type Kit struct {
	Dark   bool
	Colors *ColorTheme
}

// Theme maps canonical source colors to mature native primitive defaults.
// LoadFonts must succeed before the first view is created.
func (k Kit) Theme() *ui.Theme {
	t := ui.LightTheme()
	if k.Dark {
		t = ui.DarkTheme()
	}
	t.Font = "BoardUI Inter"
	t.FontSize = Typography("body-regular").Size
	t.Background = k.Color("background-full")
	t.Text = k.Color("text-primary")
	t.TextMuted = k.Color("text-secondary")
	t.Surface = k.Color("background-primary-default")
	t.SurfaceHover = k.Color("background-primary-hover")
	t.SurfacePressed = k.Color("background-primary-active")
	t.Border = k.Color("border-button-default")
	t.Focus = k.Color("border-focus-ring")
	t.FocusRingWidth, t.FocusRingOffset = 2, 2
	t.Accent = k.Color("accent-500")
	t.AccentText = k.Color("text-on-accent")
	t.AccentHover = k.Color("accent-600")
	t.AccentPressed = k.Color("accent-800")
	t.InactiveAccent = k.Color("native-inactive-accent")
	t.Danger = k.Color("text-error-primary")
	t.Success = k.Color("notification-success-foreground")
	t.Warning = k.Color("status-yellow-text")
	t.Radius = Geometry("input", "medium").Radius
	t.Selection = k.Color("native-selection")
	t.Inverse = k.Color("native-inverse")
	t.InverseText = k.Color("native-inverse-text")
	t.Scrollbar = k.Color("native-scrollbar")
	t.ScrollbarWidth = 4
	return t
}

// Apply installs the source theme for this view.
func (k Kit) Apply() {
	c := ui.Current()
	c.SetTheme(k.Theme())
	c.SetMenuPresentation(ui.PopoverMenus)
}

// Text applies one complete BoardUI typography record to a native text element.
func (k Kit) Text(text, name string) ui.Element {
	return ui.Text(text).Style(typeStyle(name), style.TextColor(k.Color("text-primary")))
}

func typeStyle(name string) style.Attr {
	t := Typography(name)
	return style.Of(style.Font(FontFamily), style.FontSize(t.Size), style.FontWeight(style.Weight(t.Weight)),
		style.FixedLineHeight(t.LineHeight), style.LetterSpacing(t.LetterSpacing))
}

func (k Kit) shadowStyle(name string) style.Attr {
	layers := k.Shadows(name)
	shadows := make([]style.BoxShadow, len(layers))
	for i, s := range layers {
		shadows[i] = style.BoxShadow{X: s.X, Y: s.Y, Blur: s.Blur, Spread: s.Spread, Color: s.Color, Inset: s.Inset}
	}
	return style.Shadow(shadows)
}

func border(width float32, c style.Color) style.Attr {
	return style.Of(style.BorderWidth(width), style.BorderColor(c))
}

func gradient(from, to style.Color, degrees float32) style.Attr {
	return ui.GradientFill(ui.LinearGradient{From: from, To: to, Angle: degrees})
}

func controlSize(width, height float32) style.Attr {
	return style.Of(style.Width(width), style.Height(height))
}

func normalizedSize(size string) string {
	if size == "" {
		return "medium"
	}
	return size
}
