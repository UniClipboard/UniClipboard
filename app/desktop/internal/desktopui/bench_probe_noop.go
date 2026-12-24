//go:build !bench_probe

package desktopui

func benchRegisterView(*historyView) {}
func benchNotifyView(*historyView)   {}
