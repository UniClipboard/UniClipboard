package headless

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
	"github.com/uniclipboard/unic/internal/testboard"
)

const (
	extHealth    = "/ext/v1/health"
	extClipboard = "/ext/v1/clipboard"
	extEvents    = "/ext/v1/events"
)

type externalFixture struct {
	derpMapURL string
	ctx        context.Context
	root       string
	bin        string
	env        []string
	http       *http.Client
	logs       []string
	nodes      int
}

type externalNode struct {
	fixture *externalFixture
	home    string
	listen  string
	env     []string
	local   *api.Client
	daemon  *process
	token   string
}

type externalReply struct {
	status int
	header http.Header
	body   []byte
}

type externalEvent struct {
	name string
	id   string
	body []byte
}

type externalMetadata struct {
	Source string `json:"source"`
	Ref    string `json:"ref"`
	Parts  []struct {
		Index int    `json:"index"`
		Name  string `json:"name"`
		MIME  string `json:"mime"`
		Size  int    `json:"size"`
	} `json:"parts"`
}

type externalWriteResult struct {
	OK     bool   `json:"ok"`
	Mode   string `json:"mode"`
	Client string `json:"client_write_id"`
	Sync   string `json:"sync_disposition"`
}

// TestProductionExternalAPI is a five-route black-box acceptance against built
// production binaries. Its directory board exercises the production adapter IPC
// with synthetic content and does not read or write the system clipboard.
func TestProductionExternalAPI(t *testing.T) {
	if os.Getenv("UNIC_HEADLESS_E2E") == "" {
		t.Skip("set UNIC_HEADLESS_E2E=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	fixture, identities, sourceDir, source := newExternalFixture(ctx, t)
	checks := []string{}
	t.Cleanup(func() {
		current, err := sourceHashes(sourceDir)
		if err != nil || !reflect.DeepEqual(source, current) {
			t.Error("source changed during external API acceptance")
		}
		writeHeadlessEvidence(t, "external-api", identities, checks)
	})

	a := fixture.node(t)
	a.start(t)
	if state, err := a.local.Config(ctx); err != nil || state.Config.ExternalAPI.Enabled {
		t.Fatal("external API was enabled in a default profile")
	}
	a.assertOff(t)
	if _, err := a.command(t, "config", "set", "external_api.listen", `"192.0.2.1:17420"`); err == nil {
		t.Fatal("unsupported non-loopback configuration was accepted")
	}
	verifyExternalBindConflict(t, a)
	a.enable(t)
	checks = append(checks, "default off without token or listener, rejected non-loopback, truthful occupied-port state, live enable")
	oldTokens := verifyExternalAccess(t, a)
	checks = append(checks, "five-route TCP isolation, plain authentication, route and origin safety, independent permissions, live and file-only token rotation revoke existing SSE")

	b := fixture.node(t)
	b.start(t)
	b.enable(t)
	pairExternalNodes(t, a, b)
	verifyExternalHeadless(t, a, b)
	checks = append(checks, "no-adapter source and write semantics, paired receipt and exact reference, SSE receipt metadata and cursor replay, headless idempotency, HTML and PNG and multi-file transfer")
	verifyExternalDesktop(t, a)
	checks = append(checks, "adapter-backed clipboard reads and writes, metadata-only change events and client write ID, stale If-Match, file validation, cleanup and bytes")
	verifyExternalSSELimit(t, a)
	checks = append(checks, "eight active SSE streams and ninth client rejected, stale cursor receives resync")

	a.restart(t)
	a.request(t, "GET", extHealth, nil, nil).expect(t, 200, "enabled state survives restart")
	for cycle := range 3 {
		if cycle != 0 {
			a.enable(t)
		}
		stream := a.events(t, "")
		// A new generation must accept the same key with different content.
		externalPut(t, a, "?mode=sync&sync=false", "cycle", clip.Text, fmt.Appendf(nil, "cycle-%d", cycle)).
			expect(t, 200, "fresh idempotency cache")
		a.config(t, "external_api.enabled", "false")
		stream.closed(t)
		until(t, "listener closes after disabling external API", func() bool { return !externalListening(a.listen) })
		a.assertNoStaging(t)
	}
	checks = append(checks, "three live disable cycles release streams, listener, staging and idempotency records")
	a.restart(t)
	if externalListening(a.listen) {
		t.Fatal("disabled listener returned after restarting the daemon")
	}
	verifyExternalTemporary(t, fixture)
	fixture.assertNoLeaks(t, append(oldTokens, a.token, b.token, externalText, externalRichHTML, externalFileOne, externalFileTwo)...)
	checks = append(checks, "enable and disable survive restart, disabling closes active SSE, temporary CLI service opens no listener or token, service logs contain no fixture secrets")
}

func newExternalFixture(ctx context.Context, t *testing.T) (*externalFixture, map[string]string, string, map[string]string) {
	t.Helper()
	base := os.TempDir()
	if runtime.GOOS == "darwin" {
		base = "/private/tmp"
	}
	dir, err := os.MkdirTemp(base, "ue")
	need(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	r := &externalFixture{ctx: ctx, root: dir, bin: filepath.Join(dir, "bin")}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, ResponseHeaderTimeout: 10 * time.Second}
	r.http = &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(transport.CloseIdleConnections)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "UNIC_") && !strings.HasPrefix(value, "DISPLAY=") && !strings.HasPrefix(value, "WAYLAND_DISPLAY=") {
			r.env = append(r.env, value)
		}
	}
	sourceDir, err := filepath.Abs("../..")
	need(t, err)
	source, err := sourceHashes(sourceDir)
	need(t, err)
	data, err := json.Marshal(source)
	need(t, err)
	identities := map[string]string{"source": fmt.Sprintf("%x", sha256.Sum256(data))}
	need(t, os.Mkdir(r.bin, 0o700))
	for _, name := range []string{"unic", "unicd"} {
		binary := filepath.Join(r.bin, name)
		installProductionBinary(ctx, t, sourceDir, name, binary)
		data, err := os.ReadFile(binary)
		need(t, err)
		identities[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return r, identities, sourceDir, source
}

func writeHeadlessEvidence(t *testing.T, scenario string, identities map[string]string, checks []string) string {
	t.Helper()
	artifacts := os.Getenv("UNIC_HEADLESS_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	artifacts = filepath.Join(artifacts, scenario)
	need(t, os.MkdirAll(artifacts, 0o700))
	status := "passed"
	if t.Failed() {
		status = "failed"
	}
	data, err := json.MarshalIndent(map[string]any{
		"status": status, "os": runtime.GOOS, "arch": runtime.GOARCH, "go": runtime.Version(),
		"production_build_tags": []string{}, "race": true, "native_clipboard": false, "sha256": identities,
		"checks": checks,
	}, "", "  ")
	need(t, err)
	need(t, os.WriteFile(filepath.Join(artifacts, "manifest.json"), data, 0o600))
	need(t, os.WriteFile(filepath.Join(artifacts, "SHA256SUMS"), fmt.Appendf(nil, "%x  manifest.json\n", sha256.Sum256(data)), 0o600))
	return artifacts
}

func (r *externalFixture) node(t *testing.T) *externalNode {
	t.Helper()
	r.nodes++
	home := filepath.Join(r.root, fmt.Sprint(r.nodes))
	need(t, os.Mkdir(home, 0o700))
	inbox := filepath.Join(r.root, fmt.Sprintf("received-%d", r.nodes))
	need(t, os.Mkdir(inbox, 0o700))
	discovery := filepath.Join(r.root, fmt.Sprintf("source-home-%d", r.nodes))
	need(t, os.Mkdir(discovery, 0o700))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	need(t, err)
	listen := listener.Addr().String()
	need(t, listener.Close())
	socket := filepath.Join(home, "u.sock")
	env := append(slices.Clone(r.env), "UNIC_HOME="+home, "UNIC_SOCK="+socket, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1",
		"HOME="+discovery, "USERPROFILE="+discovery, "XDG_DATA_HOME="+filepath.Join(discovery, "data"),
		"LOCALAPPDATA="+filepath.Join(discovery, "local"), "UC_PROFILE=")
	n := &externalNode{fixture: r, home: home, listen: listen, env: env, local: api.NewClient(socket)}
	cfg := fmt.Appendf(nil, "[telemetry]\nenabled = false\n[external_api]\nlisten = %q\n[storage]\ninbox = %q\n", listen, inbox)
	if r.derpMapURL != "" {
		cfg = fmt.Appendf(cfg, "[sync]\nderp_map_url = %q\n", r.derpMapURL)
	}
	need(t, os.WriteFile(filepath.Join(home, "config.toml"), cfg, 0o600))
	if _, err = n.command(t, "migrate", "--initialize-empty", "--target", home, "--json"); err != nil {
		var exited *exec.ExitError
		var diagnostic struct{ Reason string }
		if errors.As(err, &exited) && json.Unmarshal(exited.Stderr, &diagnostic) == nil {
			if slices.Contains([]string{"source_unknown", "source_target_overlap", "source_present", "target_unavailable", "lock_failed", "state_invalid", "state_unavailable"}, diagnostic.Reason) {
				t.Fatalf("initialize isolated profile: %s", diagnostic.Reason)
			}
		}
		t.Fatalf("initialize isolated profile: %v", err)
	}
	return n
}

func (r *externalFixture) start(t *testing.T, binary string, args, env []string) *process {
	t.Helper()
	path := filepath.Join(r.root, fmt.Sprintf("process-%d.log", len(r.logs)))
	r.logs = append(r.logs, path)
	return start(t, binary, args, env, path)
}

func (n *externalNode) start(t *testing.T) {
	t.Helper()
	n.startBinary(t, filepath.Join(n.fixture.bin, "unicd"))
}

func (n *externalNode) startBinary(t *testing.T, binary string) {
	t.Helper()
	n.daemon = n.fixture.start(t, binary, nil, n.env)
	until(t, "isolated daemon ready", func() bool {
		state, err := n.local.Service(n.fixture.ctx)
		return err == nil && state.PID == n.daemon.cmd.Process.Pid
	})
}

func (n *externalNode) restart(t *testing.T) {
	t.Helper()
	state, err := n.local.Service(n.fixture.ctx)
	need(t, err)
	need(t, n.local.StopService(n.fixture.ctx, state.ID))
	select {
	case <-n.daemon.done:
	case <-time.After(12 * time.Second):
		t.Fatal("daemon did not finish its graceful shutdown")
	}
	n.start(t)
}

func (n *externalNode) command(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.CommandContext(n.fixture.ctx, filepath.Join(n.fixture.bin, "unic"), args...)
	cmd.Env = n.env
	return cmd.Output()
}

func (n *externalNode) config(t *testing.T, key, value string) {
	t.Helper()
	if _, err := n.command(t, "config", "set", key, value); err != nil {
		t.Fatalf("applying %s: %v", key, err)
	}
}

func (n *externalNode) assertOff(t *testing.T) {
	t.Helper()
	if externalListening(n.listen) {
		t.Fatal("disabled external API opened a TCP listener")
	}
	if _, err := os.Lstat(filepath.Join(n.home, "external-api.token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("disabled external API touched the token file")
	}
	n.assertNoStaging(t)
}

func (n *externalNode) assertNoStaging(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(n.home, "external-api-staging")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("inactive external API retained its temporary directory")
	}
}

func externalListening(address string) bool {
	conn, err := net.DialTimeout("tcp", address, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (n *externalNode) enable(t *testing.T) {
	t.Helper()
	n.config(t, "external_api.enabled", "true")
	token, err := n.command(t, "api", "token", "show")
	need(t, err)
	n.token = strings.TrimSpace(string(token))
	if n.token == "" {
		t.Fatal("CLI returned no external API token")
	}
	info, err := os.Lstat(filepath.Join(n.home, "external-api.token"))
	need(t, err)
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatal("external token file is not private and regular")
	}
	n.request(t, "GET", extHealth, nil, nil).expect(t, 200, "enable applies without restart")
}

func (n *externalNode) open(ctx context.Context, t *testing.T, method, path string, body io.Reader, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+n.listen+path, body)
	if err != nil {
		t.Fatal("could not construct external API request")
	}
	req.Header.Set("Authorization", "Bearer "+n.token)
	for key, value := range headers {
		if key == "Host" {
			req.Host = value
		} else if value == "" {
			req.Header.Del(key)
		} else {
			req.Header.Set(key, value)
		}
	}
	resp, err := n.fixture.http.Do(req)
	if err != nil {
		// The request URL can deliberately contain the synthetic token.
		t.Fatal("external API request did not return an HTTP response")
	}
	return resp
}

func (n *externalNode) request(t *testing.T, method, path string, body io.Reader, headers map[string]string) externalReply {
	t.Helper()
	ctx, cancel := context.WithTimeout(n.fixture.ctx, 12*time.Second)
	defer cancel()
	resp := n.open(ctx, t, method, path, body, headers)
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	need(t, err)
	return externalReply{status: resp.StatusCode, header: resp.Header, body: data}
}

func (r externalReply) expect(t *testing.T, want int, label string) {
	t.Helper()
	if r.status != want {
		t.Fatalf("%s: HTTP %d, want %d", label, r.status, want)
	}
	if r.header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("%s: response permitted cross-origin access", label)
	}
}

func (r externalReply) reason(t *testing.T, expected string) {
	t.Helper()
	var failure struct{ Reason string }
	if json.Unmarshal(r.body, &failure) != nil || failure.Reason != expected {
		t.Fatalf("HTTP error did not report %s", expected)
	}
}

func externalPut(t *testing.T, node *externalNode, target, key, mimeType string, body []byte) externalReply {
	t.Helper()
	return node.request(t, "PUT", extClipboard+target, bytes.NewReader(body), map[string]string{"Content-Type": mimeType, "Idempotency-Key": key})
}

func verifyExternalBindConflict(t *testing.T, a *externalNode) {
	t.Helper()
	lock, err := net.Listen("tcp4", a.listen)
	need(t, err)
	defer func() { _ = lock.Close() }()
	if _, err = a.command(t, "config", "set", "external_api.enabled", "true"); err == nil {
		t.Fatal("occupied port was reported to the CLI as applied")
	}
	state, err := a.local.Config(a.fixture.ctx)
	need(t, err)
	if state.ApplyError == "" {
		t.Fatal("occupied port had no configuration apply error")
	}
	a.config(t, "external_api.enabled", "false")
}

func verifyExternalAccess(t *testing.T, a *externalNode) []string {
	t.Helper()
	cases := []struct {
		label  string
		path   string
		header map[string]string
		status int
	}{
		{"missing authorization", extHealth, map[string]string{"Authorization": ""}, 401},
		{"wrong authorization", extHealth, map[string]string{"Authorization": "Bearer wrong"}, 401},
		{"query credentials", extHealth + "?token=" + url.QueryEscape(a.token), nil, 400},
		{"forbidden origin", extHealth, map[string]string{"Origin": "http://localhost"}, 403},
		{"forbidden host", extHealth, map[string]string{"Host": "fixture.invalid"}, 403},
		{"control socket route on TCP", "/v1/config", nil, 404},
		{"lifecycle route on TCP", "/v1/service", nil, 404},
	}
	for _, tc := range cases {
		a.request(t, "GET", tc.path, nil, tc.header).expect(t, tc.status, tc.label)
	}
	a.config(t, "external_api.allow_read", "false")
	a.request(t, "GET", extClipboard, nil, nil).expect(t, 403, "read denied while write stays enabled")
	a.request(t, "GET", extEvents, nil, nil).expect(t, 403, "SSE denied with read disabled")
	externalPut(t, a, "", "", clip.Text, []byte("permission fixture")).expect(t, 200, "write allowed without read")
	a.config(t, "external_api.allow_read", "true")
	a.config(t, "external_api.allow_write", "false")
	a.request(t, "GET", extClipboard+"?source=received", nil, nil).expect(t, 204, "read allowed without write")
	externalPut(t, a, "", "", clip.Text, []byte("denied fixture")).expect(t, 403, "write denied with read allowed")
	a.config(t, "external_api.allow_write", "true")
	externalPut(t, a, "", "", clip.Text, bytes.Repeat([]byte("a"), (4<<20)+1)).expect(t, 413, "text request limit")

	old := verifyExternalRotation(t, a, a)
	wrongSocket := *a
	wrongSocket.env = append(slices.Clone(a.env), "UNIC_SOCK="+filepath.Join(a.home, "absent.sock"))
	return []string{old, verifyExternalRotation(t, a, &wrongSocket)}
}

func verifyExternalRotation(t *testing.T, live, command *externalNode) string {
	t.Helper()
	stream := live.events(t, "")
	old := live.token
	rotated, err := command.command(t, "api", "token", "rotate")
	need(t, err)
	live.token = strings.TrimSpace(string(rotated))
	if live.token == "" || live.token == old {
		t.Fatal("CLI did not rotate the external API token")
	}
	// Active clients must close even if no new request reaches the listener.
	stream.closed(t)
	live.request(t, "GET", extHealth, nil, map[string]string{"Authorization": "Bearer " + old}).expect(t, 401, "rotated token rejected")
	live.request(t, "GET", extHealth, nil, nil).expect(t, 200, "new token authorized")
	return old
}

func pairExternalNodes(t *testing.T, a, b *externalNode) {
	t.Helper()
	ctx := a.fixture.ctx
	ticket, err := a.local.ExportTicket(ctx)
	if err != nil {
		t.Fatal("could not export the synthetic pairing ticket")
	}
	started := time.Now()
	_, err = b.local.Pair(ctx, ticket)
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		status, reason := 0, "transport"
		if response, ok := errors.AsType[*api.Error](err); ok {
			status, reason = response.Status, "other"
			switch response.Reason {
			case "timeout", "unavailable", "identity_mismatch", "invalid_argument", "permission_denied", "unsupported":
				reason = response.Reason
			}
		}
		t.Fatalf("pair submission failed elapsed_ms=%d http=%d reason=%s", elapsed, status, reason)
	}
	t.Logf("pair submission accepted elapsed_ms=%d", elapsed)
	var pendingA, pendingB api.PendingPeer
	until(t, "isolated mutual pending approvals", func() bool {
		x, e := a.local.Pending(ctx)
		y, f := b.local.Pending(ctx)
		if e != nil || f != nil || len(x) != 1 || len(y) != 1 || x[0].Fingerprint != y[0].Fingerprint {
			return false
		}
		pendingA, pendingB = x[0], y[0]
		return true
	})
	for i, n := range []*externalNode{a, b} {
		pending := []api.PendingPeer{pendingA, pendingB}[i]
		_, err := n.local.Approve(ctx, pending.ID, api.Approval{Fingerprint: pending.Fingerprint, Revision: pending.Revision, Bindings: pending.Bindings})
		need(t, err)
	}
	until(t, "isolated connected peer on both daemons", func() bool {
		x, e := a.local.Status(ctx)
		y, f := b.local.Status(ctx)
		return e == nil && f == nil && len(x.Peers) == 1 && len(y.Peers) == 1 && x.Peers[0].Connected && y.Peers[0].Connected
	})
}

const (
	externalText     = "external-api-synthetic-private-value"
	externalRichHTML = "<b>synthetic-private-HTML</b>"
	externalFileOne  = "private-upload-bytes-one"
	externalFileTwo  = "private-upload-bytes-two"
)

func verifyExternalHeadless(t *testing.T, a, b *externalNode) {
	t.Helper()
	unavailable := a.request(t, "GET", extClipboard, nil, nil)
	unavailable.expect(t, 503, "headless system read")
	unavailable.reason(t, "clipboard_unavailable")
	externalPut(t, a, "?mode=system", "", clip.Text, []byte(externalText)).expect(t, 503, "headless system write")
	a.request(t, "GET", extClipboard+"?source=auto", nil, nil).expect(t, 204, "auto read does not return local history")
	stream := b.events(t, "")
	first := externalPut(t, a, "", "text-key", clip.Text, []byte(externalText))
	first.expect(t, 200, "auto headless write commits and sends")
	result := first.writeResult(t, "sync")
	if result.Sync != "queued" {
		t.Fatal("paired headless write did not queue sync")
	}
	t.Log("Waiting for the queued text receipt.")
	textEvent := stream.next(t, "clipboard.changed")
	ref := textEvent.ref(t, "received", externalText, a.token, b.token)
	assertExternalBytes(t, b, extClipboard+"?source=received&ref="+url.QueryEscape(ref), clip.Text, []byte(externalText))
	metadata := b.metadata(t, "?source=auto")
	if metadata.Source != "received" || metadata.Ref != ref {
		t.Fatal("auto mode did not identify the received record")
	}

	retry := externalPut(t, a, "", "text-key", clip.Text, []byte(externalText))
	retry.expect(t, 200, "same-key retry")
	if !bytes.Equal(first.body, retry.body) {
		t.Fatal("same-key retry changed the write response")
	}
	externalPut(t, a, "", "text-key", clip.Text, []byte("mismatch")).expect(t, 409, "changed body with same key")

	payload, err := json.Marshal(map[string]string{"text": "rich fallback", "html": externalRichHTML})
	need(t, err)
	externalPut(t, a, "", "", "application/json", payload).expect(t, 200, "headless HTML write")
	t.Log("Waiting for the queued HTML receipt.")
	richEvent := stream.next(t, "clipboard.changed")
	richRef := richEvent.ref(t, "received", externalRichHTML)
	assertExternalRepresentation(t, b, "?source=received&ref="+url.QueryEscape(richRef), clip.HTML, []byte(externalRichHTML))
	assertExternalBytes(t, b, extClipboard+"?source=received&ref="+url.QueryEscape(ref), clip.Text, []byte(externalText))
	stream.close()
	t.Log("Reconnecting with the first receipt cursor.")
	resumed := b.events(t, textEvent.id)
	if event := resumed.next(t, "clipboard.changed"); event.id != richEvent.id {
		t.Fatal("SSE reconnect did not replay the missing event in order")
	}

	pngBytes := externalPNG(t)
	externalPut(t, a, "?mode=sync", "", clip.PNG, pngBytes).expect(t, 200, "headless PNG write")
	t.Log("Waiting for the queued PNG receipt.")
	pngRef := resumed.next(t, "clipboard.changed").ref(t, "received")
	assertExternalBytes(t, b, extClipboard+"?source=received&ref="+url.QueryEscape(pngRef), clip.PNG, pngBytes)

	contentType, body := externalMultipart(t, "")
	externalPut(t, a, "?mode=sync", "", contentType, body).expect(t, 200, "headless multi-file upload")
	t.Log("Waiting for the queued file receipt.")
	fileRef := resumed.next(t, "clipboard.changed").ref(t, "received", externalFileOne, externalFileTwo, "one.txt", "two.txt")
	assertExternalFiles(t, b, "?source=received&ref="+url.QueryEscape(fileRef))
	resumed.close()
	a.assertStageEmpty(t)
}

func verifyExternalDesktop(t *testing.T, a *externalNode) {
	t.Helper()
	board := testboard.Dir(filepath.Join(a.fixture.root, "board"))
	need(t, os.Mkdir(string(board), 0o700))
	exe, err := os.Executable()
	need(t, err)
	adapter := a.fixture.start(t, exe, []string{"-test.run=^TestAdapterProcess$"}, append(slices.Clone(a.env), "UNIC_ADAPTER_FIXTURE=1", "UNIC_BOARD="+string(board)))
	defer adapter.stop()
	until(t, "production adapter command admission", func() bool { _, err := a.local.Clipboard(a.fixture.ctx); return err == nil })
	a.request(t, "GET", extClipboard, nil, nil).expect(t, 204, "empty system clipboard")
	stream := a.events(t, "")
	first := externalPut(t, a, "", "system-key", clip.Text, []byte(externalText))
	first.expect(t, 200, "auto desktop write")
	apply := first.writeResult(t, "system")
	event := stream.next(t, "clipboard.changed")
	event.ref(t, "system", externalText, a.token, string(board))
	var changed struct {
		Client string `json:"client_write_id"`
	}
	need(t, json.Unmarshal(event.body, &changed))
	if changed.Client != apply.Client {
		t.Fatal("system SSE did not identify its originating external write")
	}
	retry := externalPut(t, a, "", "system-key", clip.Text, []byte(externalText))
	retry.expect(t, 200, "identical system retry")
	if !bytes.Equal(retry.body, first.body) {
		t.Fatal("system retry returned a new result")
	}
	assertExternalBytes(t, a, extClipboard, clip.Text, []byte(externalText))
	externalPut(t, a, "?mode=sync", "", clip.Text, []byte("sync only fixture")).expect(t, 200, "sync-only write with an active adapter")
	assertExternalBytes(t, a, extClipboard, clip.Text, []byte(externalText))

	before := a.request(t, "GET", extClipboard, nil, nil)
	before.expect(t, 200, "record a system snapshot tag")
	etag := before.header.Get("ETag")
	if etag == "" {
		t.Fatal("system snapshot omitted its ETag")
	}
	need(t, board.Write(snapshot("manual replacement")))
	a.request(t, "GET", extClipboard+"/parts/0", nil, map[string]string{"If-Match": etag}).expect(t, 409, "If-Match guards actual clipboard bytes")
	stream.next(t, "clipboard.changed").ref(t, "system", "manual replacement")
	stream.close()

	payload, err := json.Marshal(map[string]string{"text": "desktop fallback", "html": externalRichHTML})
	need(t, err)
	externalPut(t, a, "?mode=system", "", "application/json", payload).expect(t, 200, "desktop HTML write")
	assertExternalRepresentation(t, a, "", clip.HTML, []byte(externalRichHTML))
	pngBytes := externalPNG(t)
	externalPut(t, a, "?mode=system", "", clip.PNG, pngBytes).expect(t, 200, "desktop PNG write")
	assertExternalBytes(t, a, extClipboard, clip.PNG, pngBytes)
	contentType, body := externalMultipart(t, "../invalid.txt")
	externalPut(t, a, "", "", contentType, body).expect(t, 400, "unsafe multipart name")
	contentType, body = externalMultipart(t, "")
	externalPut(t, a, "?mode=system", "file-key", contentType, body).expect(t, 200, "multi-file desktop upload")
	latestType, latestBody := externalMultipart(t, "")
	externalPut(t, a, "?mode=system", "file-key", latestType, latestBody).expect(t, 200, "multipart retry accepts a new boundary")
	assertExternalFiles(t, a, "")
	a.assertStageEmpty(t)
}

func externalPNG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	need(t, png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return out.Bytes()
}

func externalMultipart(t *testing.T, badName string) (string, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for i, value := range []string{externalFileOne, externalFileTwo} {
		name := []string{"one.txt", "two.txt"}[i]
		if badName != "" {
			name = badName
		}
		header := textproto.MIMEHeader{
			"Content-Disposition": {mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": name})},
			"Content-Type":        {"application/octet-stream"},
		}
		part, err := writer.CreatePart(header)
		need(t, err)
		_, err = io.WriteString(part, value)
		need(t, err)
	}
	need(t, writer.Close())
	return writer.FormDataContentType(), body.Bytes()
}

func (n *externalNode) assertStageEmpty(t *testing.T) {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(n.home, "external-api-staging"))
	if !errors.Is(err, os.ErrNotExist) && (err != nil || len(files) != 0) {
		t.Fatal("completed upload left temporary files")
	}
}

func (n *externalNode) metadata(t *testing.T, query string) externalMetadata {
	t.Helper()
	r := n.request(t, "GET", extClipboard+query, nil, map[string]string{"Accept": "application/json"})
	r.expect(t, 200, "clipboard metadata")
	if bytes.Contains(r.body, []byte(n.fixture.root)) || bytes.Contains(r.body, []byte(n.token)) {
		t.Fatal("clipboard metadata exposed a path or token")
	}
	var metadata externalMetadata
	need(t, json.Unmarshal(r.body, &metadata))
	return metadata
}

func partURL(index int, query string) string {
	return fmt.Sprintf("%s/parts/%d%s", extClipboard, index, query)
}

func assertExternalBytes(t *testing.T, node *externalNode, path, contentType string, expected []byte) {
	t.Helper()
	r := node.request(t, "GET", path, nil, map[string]string{"Accept": contentType})
	r.expect(t, 200, "clipboard representation")
	actual, _, err := mime.ParseMediaType(r.header.Get("Content-Type"))
	if err != nil || actual != contentType || !bytes.Equal(expected, r.body) {
		t.Fatal("clipboard representation returned the wrong type or bytes")
	}
}

func assertExternalRepresentation(t *testing.T, node *externalNode, query, format string, expected []byte) {
	t.Helper()
	for _, part := range node.metadata(t, query).Parts {
		if part.MIME == format {
			assertExternalBytes(t, node, partURL(part.Index, query), format, expected)
			return
		}
	}
	t.Fatal("clipboard metadata omitted a representation")
}

func assertExternalFiles(t *testing.T, node *externalNode, query string) {
	t.Helper()
	want := map[string]string{"one.txt": externalFileOne, "two.txt": externalFileTwo}
	for _, p := range node.metadata(t, query).Parts {
		value, ok := want[p.Name]
		if !ok || p.Size != len(value) {
			t.Fatal("invalid file metadata")
		}
		r := node.request(t, "GET", partURL(p.Index, query), nil, nil)
		r.expect(t, 200, "download uploaded file")
		disposition, parameters, err := mime.ParseMediaType(r.header.Get("Content-Disposition"))
		if err != nil || disposition != "attachment" || parameters["filename"] != p.Name || r.header.Get("Content-Length") != fmt.Sprint(len(value)) || string(r.body) != value {
			t.Fatal("download did not return expected bytes and safe file headers")
		}
		delete(want, p.Name)
	}
	if len(want) != 0 {
		t.Fatal("one or more uploaded files did not survive staging cleanup")
	}
}

func (r externalReply) writeResult(t *testing.T, mode string) externalWriteResult {
	t.Helper()
	var result externalWriteResult
	if json.Unmarshal(r.body, &result) != nil || !result.OK || result.Mode != mode || result.Client == "" || result.Sync == "" {
		t.Fatal("invalid successful write response")
	}
	return result
}

type externalStream struct {
	cancel context.CancelFunc
	body   io.ReadCloser
	frames <-chan externalEvent
	done   <-chan struct{}
}

func (n *externalNode) events(t *testing.T, cursor string) externalStream {
	t.Helper()
	ctx, cancel := context.WithCancel(n.fixture.ctx)
	t.Cleanup(cancel)
	res := n.open(ctx, t, "GET", extEvents, nil, map[string]string{"Last-Event-ID": cursor})
	t.Cleanup(func() { _ = res.Body.Close() })
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("Cache-Control") != "no-cache" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("invalid SSE response (HTTP %d)", res.StatusCode)
	}
	frames := make(chan externalEvent, 128)
	done := make(chan struct{})
	go scanExternalEvents(ctx, res.Body, frames, done)
	stream := externalStream{cancel: cancel, body: res.Body, frames: frames, done: done}
	stream.next(t, "ready")
	return stream
}

func scanExternalEvents(ctx context.Context, body io.Reader, frames chan<- externalEvent, done chan<- struct{}) {
	defer close(done)
	defer close(frames)
	scanner := bufio.NewScanner(body)
	var frame externalEvent
	for scanner.Scan() {
		value := scanner.Text()
		switch {
		case strings.HasPrefix(value, "event:"):
			frame.name = strings.TrimSpace(strings.TrimPrefix(value, "event:"))
		case strings.HasPrefix(value, "id:"):
			frame.id = strings.TrimSpace(strings.TrimPrefix(value, "id:"))
		case strings.HasPrefix(value, "data:"):
			frame.body = append(frame.body, strings.TrimSpace(strings.TrimPrefix(value, "data:"))...)
		case value == "" && frame.name != "":
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
			frame = externalEvent{}
		}
	}
}

func (s externalStream) next(t *testing.T, want string) externalEvent {
	t.Helper()
	select {
	case frame, ok := <-s.frames:
		if !ok || frame.name != want {
			t.Fatalf("did not receive expected SSE event %s", want)
		}
		return frame
	case <-time.After(12 * time.Second):
		t.Fatalf("timed out waiting for SSE event %s", want)
		return externalEvent{}
	}
}

func (s externalStream) close() {
	s.cancel()
	_ = s.body.Close()
}

func (s externalStream) closed(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(8 * time.Second):
		t.Fatal("server retained an active SSE connection")
	}
}

func (e externalEvent) ref(t *testing.T, source string, privacy ...string) string {
	t.Helper()
	if e.id == "" {
		t.Fatal("change notification omitted cursor")
	}
	var event struct{ Source, Ref string }
	need(t, json.Unmarshal(e.body, &event))
	if event.Source != source || source == "received" && event.Ref == "" {
		t.Fatal("change notification did not identify its origin and receipt")
	}
	for _, secret := range privacy {
		if bytes.Contains(e.body, []byte(secret)) {
			t.Fatal("change notification leaked content, path, name, or token")
		}
	}
	var fields map[string]json.RawMessage
	need(t, json.Unmarshal(e.body, &fields))
	allowed := []string{"seq", "source", "ref", "origin", "kind", "formats", "part_count", "client_write_id", "timestamp_ms"}
	for name := range fields {
		if !slices.Contains(allowed, name) {
			t.Fatal("change notification included a field outside the metadata contract")
		}
	}
	return event.Ref
}

func verifyExternalSSELimit(t *testing.T, a *externalNode) {
	t.Helper()
	stale := a.events(t, "18446744073709551615")
	stale.next(t, "resync")
	streams := []externalStream{stale}
	for range 7 {
		streams = append(streams, a.events(t, ""))
	}
	a.request(t, "GET", extEvents, nil, nil).expect(t, 429, "SSE admission limit")
	for _, stream := range streams {
		stream.close()
	}
}

func verifyExternalTemporary(t *testing.T, fixture *externalFixture) {
	t.Helper()
	n := fixture.node(t)
	need(t, os.WriteFile(filepath.Join(n.home, "config.toml"), fmt.Appendf(nil, "[telemetry]\nenabled = false\n[external_api]\nenabled = true\nlisten = %q\n", n.listen), 0o600))
	watch := fixture.start(t, filepath.Join(fixture.bin, "unic"), []string{"dev", "watch"}, n.env)
	until(t, "CLI started its temporary service", func() bool {
		state, err := n.local.Service(fixture.ctx)
		return err == nil && state.Mode == servicelifecycle.ModeCLITemporary
	})
	n.assertOff(t)
	watch.stop()
	until(t, "temporary service retired with its CLI", func() bool {
		_, err := n.local.Service(fixture.ctx)
		return errors.Is(err, api.ErrNoDaemon)
	})
}

func (r *externalFixture) assertNoLeaks(t *testing.T, values ...string) {
	t.Helper()
	for _, log := range r.logs {
		body, err := os.ReadFile(log)
		need(t, err)
		if bytes.Contains(body, []byte("DATA RACE")) {
			t.Fatal("a production process detected a data race")
		}
		for _, value := range values {
			if value != "" && bytes.Contains(body, []byte(value)) {
				t.Fatal("a production process logged an API secret or clipboard value")
			}
		}
	}
}
