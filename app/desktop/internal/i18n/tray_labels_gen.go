// Code generated from locales.json. DO NOT EDIT.
package i18n

// TrayLabels resolves the private tray menu without loading the full catalogue.
func TrayLabels(language string) (open, quit string) {
	switch language {
	case "en":
		return "Open main window", "Quit"
	case "ja":
		return "メインウィンドウを開く", "終了"
	case "pt-BR":
		return "Abrir janela principal", "Sair"
	case "ru":
		return "Открыть главное окно", "Выход"
	default:
		return "打开主窗口", "退出"
	}
}
