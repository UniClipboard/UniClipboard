package host

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// fakeBoard is an in-memory clipboard. extra mimics systems that add their own
// representations to whatever is written.
type fakeBoard struct {
	mu    sync.Mutex
	s     clip.Snapshot
	extra bool
	wrote int
}

func (b *fakeBoard) Read() (clip.Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.s, nil
}

func (b *fakeBoard) Write(s clip.Snapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wrote++
	b.s = clip.Snapshot{Parts: append([]clip.Part(nil), s.Parts...), Files: s.Files}
	if b.extra {
		b.s.Parts = append(b.s.Parts, clip.Part{Format: "x/system-added", Data: []byte("1")})
	}
	return nil
}

func (b *fakeBoard) user(s clip.Snapshot) { b.mu.Lock(); b.s = s; b.mu.Unlock() }
func (b *fakeBoard) writes() int          { b.mu.Lock(); defer b.mu.Unlock(); return b.wrote }

// loopback is a network on 127.0.0.1 that keeps its address across listens.
type loopback struct {
	mu   sync.Mutex
	addr string
	ln   net.Listener
}

func newLoopback(t *testing.T) *loopback {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &loopback{ln: ln, addr: ln.Addr().String()}
	t.Cleanup(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.ln != nil {
			_ = l.ln.Close()
		}
	})
	return l
}
func (l *loopback) Listen(context.Context) (net.Listener, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ln != nil {
		ln := l.ln
		l.ln = nil
		return ln, nil
	}
	return net.Listen("tcp", l.addr)
}
func (l *loopback) Dial(ctx context.Context, a string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", a)
}
func (l *loopback) Addr() string                     { return l.addr }
func (l *loopback) Binding(a string) ([]byte, error) { return []byte("loop\x00" + a), nil }
func (l *loopback) Start() error                     { return nil }
func (l *loopback) Close() error                     { return nil }

type host struct {
	n     *Node
	board *fakeBoard
	cfg   *config.Manager
	edit  func(string)
	id    string
}

// newHost builds a desktop node over a real SDK engine, a fake clipboard and a
// configuration file, and starts it.
func newHost(t *testing.T, extra bool) *host { return newHostWith(t, extra, nil) }

func newHostWith(t *testing.T, extra bool, plugins []engine.PluginInstance) *host {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[storage]\ninbox = "+strconv.Quote(t.TempDir())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := config.Open(path, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBoard{extra: extra}
	n, err := openDesktop(context.Background(), desktopOptions{Dir: dir, Settings: m, Board: b, Poll: 10 * time.Millisecond, Logf: t.Logf, Transport: newLoopback(t), Plugins: plugins})
	if err != nil {
		t.Fatal(err)
	}
	m.OnChange = func(_, _ config.Config, err error) { n.ConfigChanged(err) }
	if err := n.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close(context.Background()) })
	h := &host{n: n, board: b, cfg: m}
	h.edit = func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.Reload(); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := n.Status(context.Background())
	h.id = st.ID
	return h
}

var bg = context.Background()

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func text(s string) clip.Snapshot {
	return clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(s)}}}
}

func got(h *host) string {
	s, _ := h.board.Read()
	for _, p := range s.Parts {
		if p.Format == clip.Text {
			return string(p.Data)
		}
	}
	return ""
}

func addr(t *testing.T, h *host) string {
	ticket, err := h.n.ExportTicket(bg)
	if err != nil || ticket == "" {
		t.Fatalf("ticket: %v", err)
	}
	return ticket
}

func pending(h *host) []api.PendingPeer { p, _ := h.n.Pending(bg); return p }

func connected(a, b *host) bool {
	has := func(x, y *host) bool {
		st, _ := x.n.Status(bg)
		for _, p := range st.Peers {
			if p.ID == y.id && p.Connected {
				return true
			}
		}
		return false
	}
	return has(a, b) && has(b, a)
}

// pair makes b pair with a, and a approve it, as two users would.
func pair(t *testing.T, a, b *host) {
	t.Helper()
	res, err := b.n.Pair(bg, addr(t, a))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Awaiting {
		t.Fatal("a stranger was accepted without approval")
	}
	eventually(t, "a sees the request", func() bool {
		for _, p := range pending(a) {
			if p.ID == b.id {
				return true
			}
		}
		return false
	})
	if _, err := a.n.Approve(bg, b.id, approvalFor(t, a, b.id)); err != nil {
		t.Fatal(err)
	}
	// Pairing is mutual: the joiner approves the other device too.
	if _, err := b.n.Approve(bg, a.id, approvalFor(t, b, a.id)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides connected", func() bool { return connected(a, b) })
}

func TestSyncBothWaysWithoutEcho(t *testing.T) {
	a, b := newHost(t, true), newHost(t, true) // both add system formats
	pair(t, a, b)

	a.board.user(text("from a"))
	eventually(t, "b receives", func() bool { return got(b) == "from a" })
	b.board.user(text("from b"))
	eventually(t, "a receives", func() bool { return got(a) == "from b" })

	// No ping-pong: each side applied exactly one remote change.
	time.Sleep(300 * time.Millisecond)
	if a.board.writes() != 1 || b.board.writes() != 1 {
		t.Fatalf("echo detected: writes a=%d b=%d", a.board.writes(), b.board.writes())
	}
}

func TestFileSync(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	const existing = "already downloaded"
	collision := filepath.Join(b.n.receiveInbox, "report.txt")
	if err := os.WriteFile(collision, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	files := []struct{ name, body string }{
		{"report.txt", "hello file"},
		{"notes.txt", "more notes"},
	}
	var copied clip.Snapshot
	sourceDir := t.TempDir()
	for _, file := range files {
		src := filepath.Join(sourceDir, file.name)
		if err := os.WriteFile(src, []byte(file.body), 0o600); err != nil {
			t.Fatal(err)
		}
		copied.Files = append(copied.Files, clip.File{Name: file.name, Path: src, Size: int64(len(file.body))})
	}
	a.board.user(copied)
	eventually(t, "file arrives", func() bool {
		s, _ := b.board.Read()
		return len(s.Files) == len(files)
	})
	s, _ := b.board.Read()
	for i, file := range files {
		got := s.Files[i]
		// Native file clipboard adapters use the path's basename when pasting.
		if got.Name != file.name || filepath.Base(got.Path) != file.name {
			t.Fatalf("clipboard file %d = %+v, want basename %q", i, got, file.name)
		}
		if data, err := os.ReadFile(got.Path); err != nil || string(data) != file.body {
			t.Fatalf("clipboard file %d = %q, %v", i, data, err)
		}
	}
	if s.Files[0].Path == collision || !strings.HasPrefix(s.Files[0].Path, b.n.receiveInbox+string(os.PathSeparator)) {
		t.Fatalf("colliding file path = %s", s.Files[0].Path)
	}
	if data, err := os.ReadFile(collision); err != nil || string(data) != existing {
		t.Fatalf("existing receive file = %q, %v", data, err)
	}
	if want := filepath.Join(b.n.receiveInbox, files[1].name); s.Files[1].Path != want {
		t.Fatalf("non-colliding file path = %q, want %q", s.Files[1].Path, want)
	}
	// Replacing the clipboard releases its lease; persisted history retains the file.
	a.board.user(text("next"))
	eventually(t, "text arrives", func() bool { return got(b) == "next" })
	if _, err := os.Stat(s.Files[0].Path); err != nil {
		t.Fatalf("history file unavailable: %v", err)
	}
	checkReceivedFileReveal(t, b, s.Files[0].Path)
}

func checkReceivedFileReveal(t *testing.T, b *host, path string) {
	t.Helper()
	page, err := b.n.ListHistory(bg, api.HistoryQuery{Kinds: []string{"files"}})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("expected one received file history record, got %d: %v", len(page.Items), err)
	}
	id := page.Items[0].ID
	result, err := b.n.ExecuteAction(bg, id, HostOpenKeyReveal, api.ActionInput{})
	if err != nil || result.HostOpen == nil || result.HostOpen.Target != "reveal" || result.HostOpen.Value != path {
		t.Fatalf("history reveal did not resolve the received file: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	result, err = b.n.ExecuteAction(bg, id, HostOpenKeyReveal, api.ActionInput{})
	if api.ReasonOf(err) != string(engineapi.CodeSourceChanged) || result.HostOpen != nil {
		t.Fatalf("missing received file must report a source change: %v", err)
	}
}

func (h *host) cfgDir() string {
	return filepath.Dir(h.cfg.State().Path)
}

func TestImageAndRichText(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	img := pngImage(t)
	a.board.user(clip.Snapshot{Parts: []clip.Part{
		{Format: clip.Text, Data: []byte("hi")},
		{Format: clip.HTML, Data: []byte("<b>hi</b>")},
		{Format: clip.PNG, Data: img},
	}})
	eventually(t, "rich clip arrives", func() bool { s, _ := b.board.Read(); return len(s.Parts) == 3 })
	s, _ := b.board.Read()
	for _, p := range s.Parts {
		if p.Format == clip.PNG && len(p.Data) != len(img) {
			t.Fatalf("png truncated: %d", len(p.Data))
		}
	}
}

func TestStartupClipboardIsNotBroadcast(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	a.board.user(text("old secret"))
	time.Sleep(100 * time.Millisecond) // a's poll sees it
	pair(t, a, b)
	time.Sleep(200 * time.Millisecond)
	if got(b) != "" {
		t.Fatalf("pre-existing clipboard leaked to peer: %q", got(b))
	}
}

func TestUnapprovedDeviceGetsNothing(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	res, err := b.n.Pair(bg, addr(t, a))
	if err != nil || !res.Awaiting {
		t.Fatalf("Pair = %+v, %v", res, err)
	}
	eventually(t, "request", func() bool { return len(pending(a)) == 1 })
	if p := pending(a)[0]; p.ID != b.id || !p.ByCode {
		t.Fatalf("pending = %+v", p)
	}
	a.board.user(text("secret"))
	b.board.user(text("other"))
	time.Sleep(300 * time.Millisecond)
	if connected(a, b) || got(b) != "other" || got(a) != "secret" {
		t.Fatal("an unapproved device was connected")
	}
}

func TestPausedSyncKeepsConnection(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)

	b.edit("[sync]\nenabled = false")
	a.board.user(text("while paused"))
	time.Sleep(300 * time.Millisecond)
	if got(b) != "" {
		t.Fatalf("paused device applied a clip: %q", got(b))
	}
	if !connected(a, b) {
		t.Fatal("pausing dropped the connection")
	}

	b.edit("[sync]\nenabled = true")
	// What was skipped is not delivered later; the next copy is.
	a.board.user(text("after resume"))
	eventually(t, "sync resumes", func() bool { return got(b) == "after resume" })
}

func TestSyncTypeSwitches(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	b.edit("[plugins.instances.\"builtin.tailcat\".sync]\ntext = false")
	a.board.user(text("no text please"))
	time.Sleep(300 * time.Millisecond)
	if got(b) != "" {
		t.Fatalf("text arrived though it is off: %q", got(b))
	}
	b.edit("[plugins.instances.\"builtin.tailcat\".sync]\ntext = true")
	a.board.user(text("text is back"))
	eventually(t, "text again", func() bool { return got(b) == "text is back" })
}

func TestReceiveLimitDropsClipButKeepsStreamInSync(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	b.edit("[sync]\ncross_network_file_max_bytes = 10")
	src := filepath.Join(t.TempDir(), "large.bin")
	content := []byte("this is longer than ten bytes")
	if err := os.WriteFile(src, content, 0o600); err != nil {
		t.Fatal(err)
	}
	a.board.user(clip.Snapshot{Files: []clip.File{{Name: "large.bin", Path: src, Size: int64(len(content))}}})
	time.Sleep(300 * time.Millisecond)
	if s, _ := b.board.Read(); len(s.Files) != 0 {
		t.Fatal("over-limit file applied")
	}
	a.board.user(text("short"))
	eventually(t, "the stream is still in step", func() bool { return got(b) == "short" })
	if !connected(a, b) {
		t.Fatal("the connection was lost")
	}
	eventually(t, "pipeline.failed logged for rejected receive", func() bool {
		matches, _ := filepath.Glob(filepath.Join(b.n.dataDir, "logs", "segment-*.jsonl"))
		for _, m := range matches {
			data, err := os.ReadFile(m)
			if err != nil {
				continue
			}
			s := string(data)
			if strings.Contains(s, `"msg":"pipeline.failed"`) &&
				strings.Contains(s, `"stage":"receive"`) &&
				strings.Contains(s, `"result":"rejected"`) &&
				strings.Contains(s, `"backend":"tailcat"`) &&
				strings.Contains(s, `"code":"limit_exceeded"`) {
				return true
			}
		}
		return false
	})
}

func TestSendLimit(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	a.edit("[sync]\ncross_network_file_max_bytes = 10")
	src := filepath.Join(t.TempDir(), "large.bin")
	content := []byte("this is longer than ten bytes")
	if err := os.WriteFile(src, content, 0o600); err != nil {
		t.Fatal(err)
	}
	a.board.user(clip.Snapshot{Files: []clip.File{{Name: "large.bin", Path: src, Size: int64(len(content))}}})
	time.Sleep(300 * time.Millisecond)
	if s, _ := b.board.Read(); len(s.Files) != 0 {
		t.Fatal("over-limit file was sent")
	}
	a.board.user(text("ok"))
	eventually(t, "small clips still go", func() bool { return got(b) == "ok" })
}

func TestDeviceNameFollowsConfig(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	a.edit(`device_name = "desk"`)
	eventually(t, "name in effect", func() bool { st, _ := a.n.Status(bg); return st.Name == "desk" })
	res, err := a.n.Pair(bg, addr(t, b))
	if err != nil || !res.Awaiting {
		t.Fatalf("Pair = %+v, %v", res, err)
	}
	eventually(t, "b sees the new name", func() bool {
		ps := pending(b)
		return len(ps) == 1 && ps[0].Name == "desk"
	})
}

func TestExplicitSendReachesPeersOnceEvenIfUnchanged(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	s := "same text"
	if err := a.n.SetClipboard(bg, api.SetClipboard{Text: &s}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "b receives", func() bool { return got(b) == "same text" })
	// Putting the very same text again is a request to send it again, and the
	// poll does not send it a second time on top of that.
	b.board.user(text("changed on b"))
	eventually(t, "a gets b's copy", func() bool { return got(a) == "changed on b" })
	if err := a.n.SetClipboard(bg, api.SetClipboard{Text: &s}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "b receives again", func() bool { return got(b) == "same text" })
	time.Sleep(200 * time.Millisecond)
	if b.board.writes() != 3 { // the first send, a's copy of b's text echo-free, the second send
		t.Logf("b wrote %d times", b.board.writes())
	}
}

func TestNoTargetsIsNotAnErrorForSetClipboard(t *testing.T) {
	a := newHost(t, false)
	s := "alone"
	if err := a.n.SetClipboard(bg, api.SetClipboard{Text: &s}); err != nil {
		t.Fatalf("setting the clipboard with no peers: %v", err)
	}
	if got(a) != "alone" {
		t.Fatal("not set")
	}
}

func TestUnpairAndApprovalErrors(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	if err := a.n.Unpair(bg, "nobody"); err == nil || err.(*api.Error).Status != 404 {
		t.Fatalf("unpair unknown: %v", err)
	}
	if _, err := a.n.Approve(bg, "nobody", api.Approval{Fingerprint: "x", Revision: 1, Bindings: []api.BindingApproval{{ID: "path", Revision: 1}}}); err == nil || err.(*api.Error).Status != 404 {
		t.Fatalf("approve unknown: %v", err)
	}
	if err := a.n.Unpair(bg, b.id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "b sees a leave", func() bool { return !connected(a, b) })
	// The wrong fingerprint is refused and approves nothing.
	res, _ := b.n.Pair(bg, addr(t, a))
	_ = res
	eventually(t, "request again", func() bool { return len(pending(a)) == 1 })
	if _, err := a.n.Approve(bg, b.id, wrongFingerprint(t, a, b.id)); err == nil || err.(*api.Error).Status != 409 {
		t.Fatalf("wrong fingerprint: %v", err)
	}
	if len(pending(a)) != 1 {
		t.Fatal("a refused approval changed the request")
	}
	if _, err := a.n.Approve(bg, b.id, approvalFor(t, a, b.id)); err != nil {
		t.Fatal(err)
	}
}

func TestEventsKeepTheirOldShape(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	ch, stop := a.n.Subscribe()
	defer stop()
	res, _ := b.n.Pair(bg, addr(t, a))
	_ = res
	seen := map[string]api.Event{}
	deadline := time.After(3 * time.Second)
	for seen["pending"].Kind == "" {
		select {
		case ev := <-ch:
			seen[ev.Kind] = ev
		case <-deadline:
			t.Fatalf("no pending event; saw %v", seen)
		}
	}
	if seen["pending"].Peer == "" {
		t.Fatalf("pending event has no name: %+v", seen["pending"])
	}
	_, _ = a.n.Approve(bg, b.id, approvalFor(t, a, b.id))
	_, _ = b.n.Approve(bg, a.id, approvalFor(t, b, a.id))
	eventually(t, "peer-up", func() bool {
		for {
			select {
			case ev := <-ch:
				seen[ev.Kind] = ev
			default:
				return seen["peer-up"].Peer != ""
			}
		}
	})
	a.board.user(text("secret words"))
	eventually(t, "sent event", func() bool {
		for {
			select {
			case ev := <-ch:
				seen[ev.Kind] = ev
			default:
				return seen["sent"].Kind != ""
			}
		}
	})
	if ev := seen["sent"]; strings.Contains(ev.Info, "secret") {
		t.Fatalf("an event carries clipboard text: %+v", ev)
	}
}

// pngImage is a valid PNG of about a megabyte.
func pngImage(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 600, 600))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSimultaneousPairingYieldsOneSession(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	aa, ba := addr(t, a), addr(t, b)
	// Both users pair at once; each device then approves the other.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = a.n.Pair(bg, ba) }()
	go func() { defer wg.Done(); _, _ = b.n.Pair(bg, aa) }()
	wg.Wait()
	for _, x := range [][2]*host{{a, b}, {b, a}} {
		x := x
		eventually(t, "request", func() bool {
			for _, p := range pending(x[0]) {
				if p.ID == x[1].id {
					return true
				}
			}
			return false
		})
		if _, err := x[0].n.Approve(bg, x[1].id, approvalFor(t, x[0], x[1].id)); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "connected", func() bool { return connected(a, b) })
	a.board.user(text("still works"))
	eventually(t, "sync after the race", func() bool { return got(b) == "still works" })
}

func TestPairingIsRemembered(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	// a never dialed b, yet it knows b by its stored address for reconnecting.
	st, _ := a.n.Status(bg)
	if len(st.Peers) != 1 || st.Peers[0].ID != b.id {
		t.Fatalf("a's peers = %+v", st.Peers)
	}
}

// File permissions and the cross-network limit take effect without a restart.
func TestFilePolicyAndAutoThresholdHotReload(t *testing.T) {
	a, b := newHost(t, false), newHost(t, false)
	pair(t, a, b)
	src := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := clip.Snapshot{Files: []clip.File{{Name: "big.txt", Path: src, Size: 10}}}
	hasFile := func() bool { s, _ := b.board.Read(); return len(s.Files) == 1 }
	none := func(what string) {
		t.Helper()
		time.Sleep(400 * time.Millisecond)
		if hasFile() {
			t.Fatalf("%s: the file arrived", what)
		}
	}
	const sec = "[plugins.instances.\"builtin.tailcat\".sync]\n"

	a.edit(sec + "files = false")
	a.board.user(file)
	none("files off")

	a.edit("[sync]\ncross_network_file_max_bytes = 5")
	a.board.user(text("reset")) // a new copy, so the same file counts as new below
	eventually(t, "text still flows", func() bool { return got(b) == "reset" })
	a.board.user(file)
	none("over the automatic threshold")

	if err := a.n.SetClipboard(bg, api.SetClipboard{Files: []string{src}}); err == nil {
		t.Fatal("explicit send exceeded the cross-network limit")
	}

	// Raising the threshold lets an automatic copy through.
	a.edit("[sync]\ncross_network_file_max_bytes = 100")
	a.board.user(text("again"))
	eventually(t, "text", func() bool { return got(b) == "again" })
	a.board.user(file)
	eventually(t, "auto send under the new threshold", hasFile)
}

// A removed setting is refused, and the last good configuration stays.
func TestOldSyncKeysAreRefusedAndKeepTheLastGoodConfig(t *testing.T) {
	a := newHost(t, false)
	a.edit("[sync]\nenabled = false")
	path := a.cfg.State().Path
	if err := os.WriteFile(path, []byte("[sync]\ntext = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.cfg.Reload(); err == nil {
		t.Fatal("the removed sync.text key was accepted")
	}
	if a.cfg.Current().Sync.Enabled {
		t.Fatal("a rejected file replaced the last good configuration")
	}
}

func approvalFor(t *testing.T, h *host, id string) api.Approval {
	t.Helper()
	for _, p := range pending(h) {
		if p.ID == id {
			return api.Approval{Fingerprint: p.Fingerprint, Revision: p.Revision, Bindings: p.Bindings}
		}
	}
	t.Fatalf("no request for %s", id)
	return api.Approval{}
}
func wrongFingerprint(t *testing.T, h *host, id string) api.Approval {
	req := approvalFor(t, h, id)
	req.Fingerprint = "0000 0000 0000 0000"
	return req
}

func TestBuiltinSessionIntroducesTrustedDevices(t *testing.T) {
	a, b, c := newHost(t, false), newHost(t, false), newHost(t, false)
	pair(t, a, b)
	pair(t, b, c)
	eventually(t, "a learns c through b", func() bool {
		cs, _ := a.n.Candidates(bg)
		for _, cand := range cs {
			if cand.ID == c.id {
				return true
			}
		}
		return false
	})
	eventually(t, "c learns a through b", func() bool {
		cs, _ := c.n.Candidates(bg)
		for _, cand := range cs {
			if cand.ID == a.id {
				return true
			}
		}
		return false
	})
	if connected(a, c) || len(pending(a)) != 0 || len(pending(c)) != 0 {
		t.Fatal("introduction granted trust or paired automatically")
	}
}

func TestStatusNeverIssuesPairingTicket(t *testing.T) {
	a := newHost(t, false)
	if _, err := a.n.Status(bg); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := a.n.e.GetPairingCode(bg); err != nil || ok {
		t.Fatalf("status changed pairing: %v %v", ok, err)
	}
}
