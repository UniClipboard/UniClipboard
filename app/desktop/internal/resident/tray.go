package resident

// Menu is an immutable snapshot. The zero item separates groups.
type Menu []Item
type Item struct {
	Label string
	Click func()
}

func (m Menu) selectItem(i int) {
	if i >= 0 && i < len(m) && m[i].Click != nil {
		m[i].Click()
	}
}

type TrayOptions struct {
	ID             string
	Icon           []byte
	IconIsTemplate bool
	ToolTip        string
	Menu           Menu
}

type Tray struct {
	platformTray

	click, rightClick func()
}

func (t *Tray) OnClick(fn func()) func() {
	t.click = fn
	return func() { t.click = nil }
}

func (t *Tray) OnRightClick(fn func()) func() {
	t.rightClick = fn
	return func() { t.rightClick = nil }
}
