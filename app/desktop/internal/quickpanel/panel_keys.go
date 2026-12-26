package quickpanel

import (
	"crypto/rand"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

type panelKeyboard [256]bool

type OpeningShortcut struct{ First, Second nativekey.Stroke }

// OpeningKeys belongs to the helper. Only the panel activation carrying the
// one-time token can drain the keys after its own listener is running.
type OpeningKeys struct {
	mu     sync.Mutex
	target uintptr
	held   panelKeyboard
	token  string
	until  time.Time
	keys   []PanelKey
	timer  *time.Timer
}

func (o *OpeningKeys) reset() {
	if o.timer != nil {
		o.timer.Stop()
	}
	o.target = 0
	o.held = panelKeyboard{}
	o.keys = nil
	o.token = ""
}

func (o *OpeningKeys) expireAfter(d time.Duration) {
	o.until = time.Now().Add(d)
	if o.timer != nil {
		o.timer.Stop()
	}
	o.timer = time.AfterFunc(d, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if time.Now().After(o.until) {
			o.reset()
		}
	})
}

// Claim upgrades the short speculative interval to a confirmed activation.
// The shell may consume Win+V before the observer sees the shortcut.
func (o *OpeningKeys) Claim() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.target == 0 || time.Now().After(o.until) {
		o.reset()
		o.target = openingForeground()
	}
	if o.target == 0 || o.token != "" {
		return ""
	}
	o.token = rand.Text()
	o.expireAfter(10 * time.Second)
	return o.token
}

func (o *OpeningKeys) Cancel(token string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if token != "" && o.token == token {
		o.reset()
	}
}

func (o *OpeningKeys) Take(token string, target Target) ([]PanelKey, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if token == "" || o.token != token {
		return nil, ErrFocus
	}
	defer o.reset()
	if target.ID != o.target || openingForeground() != o.target || time.Now().After(o.until) {
		return nil, ErrFocus
	}
	return o.keys, nil
}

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
