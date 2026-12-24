package desktopkit

import (
	"fmt"

	"github.com/egoist/mygo/style"
)

func FormatBytes(n int64) string {
	const u = "KMGT"
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n)/1024, 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %cB", f, u[i])
}

func CardBorder(k Kit) style.Color {
	if k.Dark {
		return k.Color("border-button-default")
	}
	return k.Color("separator-border")
}

func WarningSurface(k Kit) (bg, edge, fg style.Color) {
	fg = k.Color("status-yellow-text")
	if k.Dark {
		return fg.Alpha(0.11), fg.Alpha(0.28), fg
	}
	bg = k.Color("background-primary-default").MixOklab(k.Color("status-yellow-background"), 0.24)
	edge = k.Color("background-primary-default").MixOklab(fg, 0.28)
	return bg, edge, fg
}

func InsetSurface(k Kit, inInspector bool) style.Color {
	if k.Dark {
		return k.WorkspaceSurface()
	}
	if inInspector {
		return k.Color("background-primary-default")
	}
	return k.Color("background-secondary-default")
}

func AccentSurface(k Kit) (bg, edge style.Color) {
	if k.Dark {
		return k.Color("accent-500").Alpha(0.12), k.Color("accent-400").Alpha(0.32)
	}
	return k.Color("accent-50"), k.Color("accent-200")
}
