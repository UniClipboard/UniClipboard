// Command external-access exercises the production mobile binding and loopback
// listener. The in-memory clipboard does not certify OS clipboard access.
package main

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uniclipboard/unic/bindings/mobile"
	"github.com/uniclipboard/unic/internal/engine/exttoken"
	"github.com/uniclipboard/unic/internal/sqldb"
)

func require(ok bool, why string) {
	if !ok {
		panic(why)
	}
}
func must[T any](v T, e error) T { require(e == nil, "operation failed"); return v }

type board struct {
	pause chan func()
	reset chan bool
	text  string
	park  chan chan *mobile.ClipboardRequest
}

func (b *board) OnEvent(raw string) {
	var event struct {
		Kind string `json:"kind"`
	}
	require(json.Unmarshal([]byte(raw), &event) == nil, "invalid event")
	if event.Kind != "capabilities" {
		return
	}
	select {
	case action := <-b.pause:
		action()
	default:
	}
}
func (b *board) OnResyncRequired(string) {
	select {
	case b.reset <- true:
	default:
	}
}
func (*board) ClipboardAvailable() bool { return true }

func (b *board) DispatchClipboard(r *mobile.ClipboardRequest) {
	select {
	case ch := <-b.park:
		ch <- r
		return
	default:
	}
	if r.Lease() != "" {
		b.text = string(r.Payload())
	}
	r.Complete("1", b.text, "", nil)
}

func main() {
	verifyBlockedSnapshots()
	dir := must(os.MkdirTemp("", "ext-mobile"))
	defer func() { require(os.RemoveAll(dir) == nil, "remove private profile") }()
	cfg := fmt.Sprintf(`{"data_dir":%q,"foreground":true}`, dir)
	newBoard := func() *board {
		return &board{pause: make(chan func(), 1), reset: make(chan bool, 1), park: make(chan chan *mobile.ClipboardRequest, 1)}
	}
	host := newBoard()
	open := func() *mobile.Engine {
		m := must(mobile.NewEngine(cfg))
		must(m.SubscribeHost(host))
		require(m.Start(nil) == nil, "startup")
		return m
	}
	m := open()
	busy := must(net.Listen("tcp", "127.0.0.1:0"))
	addr := busy.Addr().String()
	save := func(enabled, read, write bool) bool {
		raw := must(m.ExternalAccess(fmt.Sprintf(`{"enabled":%t,"listen":%q,"allow_read":%t,"allow_write":%t}`, enabled, addr, read, write)))
		var st struct {
			Listening bool
			Error     string `json:"listen_error"`
		}
		require(json.Unmarshal([]byte(raw), &st) == nil && !strings.Contains(raw, "unic_ext_"), "status")
		require(!enabled || st.Listening || st.Error != "", "missing bind error")
		return st.Listening
	}
	off := func() {
		c, e := net.DialTimeout("tcp", addr, time.Second)
		if e == nil {
			_ = c.Close()
			panic("listener survived")
		}
		_, e = os.Stat(filepath.Join(dir, "external-api-staging"))
		require(os.IsNotExist(e), "staging survived")
	}
	require(!save(true, true, true), "busy")
	save(false, true, true)
	require(busy.Close() == nil, "release busy port")
	off()
	for range 3 {
		require(save(true, true, true), "bind")
		save(false, true, true)
		off()
	}
	require(save(true, true, true), "enable")
	_, err := os.Stat(filepath.Join(dir, exttoken.Filename))
	require(os.IsNotExist(err), "automatic token")
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	token := ""
	request := func(path, body string, status int) *http.Response {
		method := "GET"
		if body != "" {
			method = "PUT"
		}
		r := must(http.NewRequest(method, "http://"+addr+"/ext/v1/"+path, strings.NewReader(body)))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			r.Header.Set("Content-Type", "text/plain")
			r.Header.Set("Idempotency-Key", "same")
		}
		resp := must(client.Do(r))
		require(resp.StatusCode == status, fmt.Sprintf("expected %d got %d", status, resp.StatusCode))
		return resp
	}
	read := func(path, body string, status int) string {
		r := request(path, body, status)
		defer func() { require(r.Body.Close() == nil, "close HTTP response") }()
		return string(must(io.ReadAll(r.Body)))
	}
	read("health", "", 401)
	token = must(m.ExternalAccess("show"))
	require(token != "", "token")
	read("health", "", 200)
	read("clipboard?source=received", "", 204)
	stream := request("events", "", 200)
	reader := bufio.NewReader(stream.Body)
	expectEvent(reader, token, "ready")
	notify := func() { require(m.UpdateHostCapabilities(`{"foreground":true}`) == nil, "capabilities") }
	wait := func(done <-chan bool, message string) {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			panic(message)
		}
	}
	// A negative revision cannot be scanned into the unsigned Engine snapshot.
	// Only touch this command's disposable profile. No history writes run while
	// the fault is active. The original revision is restored before proceeding.
	db := must(sql.Open(sqldb.Driver, filepath.Join(dir, "unic.db")))
	defer func() { require(db.Close() == nil, "close fixture database") }()
	toggleSnapshotFault := func() {
		must(db.Exec("UPDATE history_state SET revision = -revision-1 WHERE id = 1"))
	}
	overflow := func(unavailable bool) {
		entered, release := make(chan bool), make(chan bool)
		host.pause <- func() { close(entered); <-release }
		notify()
		wait(entered, "event not dispatched")
		for range 160 {
			notify()
		}
		if unavailable {
			toggleSnapshotFault()
			_, err := m.GetState()
			require(err != nil, "snapshot still available")
		}
		close(release)
		if unavailable {
			select {
			case <-host.reset:
				panic("reset before snapshot recovery")
			case <-time.After(450 * time.Millisecond):
			}
		}
	}
	recovered := func() {
		wait(host.reset, "missing overflow notification")
		nextEvent := make(chan bool)
		host.pause <- func() { close(nextEvent) }
		notify()
		wait(nextEvent, "event forwarding stopped after overflow")
	}
	overflow(true)
	toggleSnapshotFault()
	must(m.GetState())
	recovered()
	expectEvent(reader, token, "resync")
	path := "clipboard?mode=system&sync=false"
	first := read(path, "private-fixture", 200)
	require(read(path, "private-fixture", 200) == first, "replay")
	read(path, "other", 409)
	expectEvent(reader, token, "clipboard.changed")
	read("clipboard", "", 200)
	require(read("clipboard/parts/0", "", 200) == "private-fixture", "part")
	next := must(m.ExternalAccess("rotate"))
	_, err = io.ReadAll(reader)
	require(err == nil, "stream not revoked")
	require(stream.Body.Close() == nil, "close event stream")
	read("health", "", 401)
	token = next
	save(true, false, false)
	read("clipboard", "", 403)
	read(path, "other", 403)
	save(true, true, true)
	read("clipboard?mode=sync&sync=false", "other", 200)
	require(m.UpdateHostCapabilities(`{"foreground":false}`) == nil, "background")
	off()
	require(m.UpdateHostCapabilities(`{"foreground":true}`) == nil, "resume")
	read("health", "", 200)
	// Replacement must let the old native callback finish a status read.
	entered, release := make(chan bool), make(chan bool)
	host.pause <- func() { close(entered); <-release; must(m.ExternalAccess("status")) }
	notify()
	wait(entered, "replacement did not reach callback")
	replaced := make(chan bool)
	go func() { must(m.SubscribeHost(host)); close(replaced) }()
	time.Sleep(50 * time.Millisecond)
	close(release)
	wait(replaced, "subscription replacement blocked")
	require(m.Close(nil) == nil, "enabled close")
	off()
	plain := must(mobile.NewEngine(cfg))
	require(plain.Start(nil) == nil, "non-host startup")
	off()
	_, err = plain.ExternalAccess("show")
	require(err != nil, "non-host credential access")
	require(plain.Close(nil) == nil, "non-host close")
	m = open()
	read("health", "", 200)
	stream = request("events", "", 200)
	reader = bufio.NewReader(stream.Body)
	expectEvent(reader, token, "ready")
	verifyInterruptedUpload(host, client, addr, token, dir, func() { save(false, true, true); off() })
	_, _ = io.ReadAll(reader)
	require(stream.Body.Close() == nil, "close event stream")
	require(m.Close(nil) == nil, "close")
	m = open()
	off()
	// Recovery also belongs to the ordinary host when HTTP is disabled.
	overflow(false)
	recovered()
	overflow(true)
	_, err = m.SubscribeHost(host)
	require(err != nil, "replacement accepted a broken snapshot")
	toggleSnapshotFault()
	recovered()
	off()

	// A successful replacement cancels the old retry before it can emit a reset.
	overflow(true)
	toggleSnapshotFault()
	start := make(chan struct{})
	finishedReplace := make(chan bool, 2)
	previous := host
	firstHost, secondHost := newBoard(), newBoard()
	for _, replacement := range []*board{firstHost, secondHost} {
		go func() {
			<-start
			must(m.SubscribeHost(replacement))
			finishedReplace <- true
		}()
	}
	close(start)
	wait(finishedReplace, "first replacement blocked")
	wait(finishedReplace, "second replacement blocked")
	delivered := make(chan *board, 3)
	for _, candidate := range []*board{previous, firstHost, secondHost} {
		candidate.pause <- func() { delivered <- candidate }
	}
	notify()
	select {
	case host = <-delivered:
		require(host != previous, "retired host still receiving")
	case <-time.After(2 * time.Second):
		panic("replacement did not receive events")
	}
	select {
	case <-delivered:
		panic("multiple hosts received one event")
	case <-previous.reset:
		panic("retired host received a late reset")
	case <-time.After(150 * time.Millisecond):
	}
	off()

	// Close must cancel even a persistent snapshot failure. There must be no
	// late notification to the old sink while its owner is being retired.
	overflow(true)
	closed := make(chan bool)
	go func() { require(m.Close(nil) == nil, "close in backoff"); close(closed) }()
	wait(closed, "close blocked in backoff")
	toggleSnapshotFault()
	select {
	case <-host.reset:
		panic("stale overflow notification")
	default:
	}
	off()
	fmt.Println("PASS bind-failure cycles auth health SSE system parts replay conflict rotation permissions sync suspend resume upload cleanup restart non-host late-callback overflow reentrant-status snapshot-recovery disabled-recovery concurrent-replacement cancel-retry")
}

func verifyInterruptedUpload(host *board, client *http.Client, addr, token, dir string, disable func()) {
	parked := make(chan *mobile.ClipboardRequest, 1)
	host.park <- parked
	finished := make(chan bool, 1)
	go func() {
		r := must(http.NewRequest("GET", "http://"+addr+"/ext/v1/clipboard", http.NoBody))
		r.Header.Set("Authorization", "Bearer "+token)
		resp, e := client.Do(r)
		if resp != nil {
			_ = resp.Body.Close()
		}
		finished <- e != nil
	}()
	var queued *mobile.ClipboardRequest
	select {
	case queued = <-parked:
	case <-time.After(3 * time.Second):
		panic("native queue not reached")
	}
	c := must(net.Dial("tcp", addr))
	defer func() { _ = c.Close() }()
	must(fmt.Fprintf(c, "PUT /ext/v1/clipboard HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: multipart/form-data; boundary=part\r\nContent-Length: 99999\r\n\r\n--part\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\n\r\nx", addr, token))
	deadline := time.Now().Add(2 * time.Second)
	for {
		files, _ := os.ReadDir(filepath.Join(dir, "external-api-staging"))
		if len(files) > 0 {
			break
		}
		require(time.Now().Before(deadline), "upload not staged")
		time.Sleep(time.Millisecond * 10)
	}
	disable()
	require(!queued.Active() && <-finished, "late host request survived")
	require(c.SetReadDeadline(time.Now().Add(time.Second)) == nil, "set read deadline")
	_, err := c.Read(make([]byte, 1))
	require(err != nil && !os.IsTimeout(err), "upload survived")
}

func expectEvent(reader *bufio.Reader, token, name string) {
	for {
		line := must(reader.ReadString('\n'))
		require(!strings.Contains(line, token) && !strings.Contains(line, "private-fixture"), "leak")
		if strings.Contains(line, "event: "+name) {
			return
		}
	}
}
