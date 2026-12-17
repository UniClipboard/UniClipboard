package quickpanel

// PanelKey is one key press routed to a panel that does not hold keyboard focus.
// Name is a command such as "enter". Text holds typed characters.
type PanelKey struct {
	Name, Text string
	Shift      bool
}

// KeyListener is implemented by platforms that can route keys to the panel
// while the target keeps keyboard focus. It cannot compose IME input.
type KeyListener interface {
	ListenKeys(Target, func(PanelKey)) (stop func(), err error)
}
