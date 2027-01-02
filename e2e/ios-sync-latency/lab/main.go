// Command lab supplies local peers and Relay for the iOS send latency experiment.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/sqldb"
	"github.com/uniclipboard/unic/internal/tcnet"
)

const (
	receiverName    = "Latency Receiver"
	maxFixtureBytes = 16 << 20
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "latency fixture:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("expected relay, seed, or inspect")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch args[0] {
	case "d5-history", "d5-audit":
		if len(args) != 2 || !filepath.IsAbs(args[1]) {
			return errors.New("expected an absolute private snapshot path")
		}
		if args[0] == "d5-history" {
			return verifyImages(ctx, args[1], json.NewEncoder(os.Stdout))
		}
		return exportAudit(ctx, args[1], json.NewEncoder(os.Stdout))
	case "d5":
		if len(args) != 2 {
			return errors.New("expected d5 ROOT")
		}
		return runD5(ctx, args[1])
	case "relay":
		ready := flags.String("ready", "", "readiness JSON file")
		delay := flags.Duration("commit-delay", 0, "delay before committing the final Relay chunk")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *ready == "" || *delay < 0 {
			return errors.New("expected relay --ready PATH [--commit-delay DURATION]")
		}
		return runRelay(ctx, *ready, *delay)
	case "seed":
		root := flags.String("root", "", "parent of the two new profiles")
		derpMap := flags.String("derp-map", "", "local DERP map URL")
		image := flags.String("png", "", "synthetic PNG fixture")
		relay := flags.String("relay", "", "local Relay URL")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *root == "" || *image == "" ||
			!loopbackURL(*derpMap) || (*relay != "" && !loopbackURL(*relay)) {
			return errors.New("expected seed --root PATH --derp-map LOOPBACK_URL --png PATH [--relay LOOPBACK_URL]")
		}
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		return seed(ctx, *root, *derpMap, *image, *relay)
	case "inspect":
		root := flags.String("root", "", "receiving profile")
		imageHash := flags.String("sha256", "", "expected fixture SHA-256")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *root == "" {
			return errors.New("expected inspect --root PATH --sha256 HEX")
		}
		return inspect(ctx, *root, *imageHash)
	default:
		return errors.New("expected relay, seed, or inspect")
	}
}

func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return false
	}
	return u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
}

func runRelay(ctx context.Context, readyPath string, delay time.Duration) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return errors.New("listen for Relay")
	}
	defer func() { _ = ln.Close() }()
	origin := "http://" + ln.Addr().String()
	ref := relayserver.New(relayserver.Config{Origin: origin})
	defer ref.Close()
	fixture := &relayFixture{
		server: ref, delay: delay, transfers: make(map[string]*relayTransfer),
		status: relayStatus{CommitDelayMs: delay.Milliseconds(), Events: []relayEvent{}},
	}
	server := &http.Server{Handler: fixture, ReadHeaderTimeout: 5 * time.Second}
	if err := writeJSONFile(readyPath, map[string]string{"url": origin}); err != nil {
		return errors.New("write Relay readiness")
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case <-ctx.Done():
		_ = server.Close()
		return nil
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.New("serve Relay")
		}
		return nil
	}
}

type relayTransfer struct {
	lastIndex    int
	delayStarted bool
}

type relayEvent struct {
	Stage      string `json:"stage"`
	ChunkIndex *int   `json:"chunk_index,omitempty"`
	StartedMs  int64  `json:"started_ms"`
	EndedMs    int64  `json:"ended_ms"`
	Status     int    `json:"status"`
	Delayed    bool   `json:"delayed,omitempty"`
}

type relayStatus struct {
	Creates       int          `json:"creates"`
	Puts          int          `json:"puts"`
	Commits       int          `json:"commits"`
	Acks          int          `json:"acks"`
	DelayCount    int          `json:"delay_count"`
	CommitDelayMs int64        `json:"commit_delay_ms"`
	Events        []relayEvent `json:"events"`
}

type relayFixture struct {
	server    *relayserver.Server
	delay     time.Duration
	mu        sync.Mutex
	transfers map[string]*relayTransfer
	status    relayStatus
}

type statusWriter struct {
	http.ResponseWriter
	status            int
	beforeWriteHeader func(int)
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	if w.beforeWriteHeader != nil {
		w.beforeWriteHeader(status)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (f *relayFixture) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodGet && req.URL.Path == "/fixture/status" {
		f.mu.Lock()
		status := f.status
		status.Events = slices.Clone(status.Events)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
		return
	}
	path := req.URL.Path
	method := req.Method
	event := relayEvent{StartedMs: time.Now().UnixMilli()}
	var envelope relaycrypto.Envelope
	switch {
	case method == http.MethodPost && strings.HasSuffix(path, "/transfers"):
		event.Stage = "create"
		// The reference relay advertises no inline upload. Preserve the JSON body
		// for its authorization checks and transfer creation.
		body, err := io.ReadAll(io.LimitReader(req.Body, relaycrypto.MaxEnvelopeJSONBytes+1))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.Unmarshal(body, &envelope)
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
	case method == http.MethodPost && strings.HasSuffix(path, "/commit"):
		event.Stage = "commit"
		parts := strings.Split(path, "/")
		if len(parts) >= 5 {
			if index, err := strconv.Atoi(parts[len(parts)-2]); err == nil {
				event.ChunkIndex = &index
				event.Delayed = f.startDelay(parts[len(parts)-4], index)
			}
		}
	case method == http.MethodPost && strings.HasSuffix(path, "/ack"):
		event.Stage = "ack"
	case method == http.MethodPut && strings.HasPrefix(path, "/_s3/"):
		event.Stage = "put"
		if index, err := strconv.Atoi(path[strings.LastIndexByte(path, '/')+1:]); err == nil {
			event.ChunkIndex = &index
		}
	default:
		// Event streams and WebSockets need the original ResponseWriter.
		f.server.ServeHTTP(w, req)
		return
	}
	if event.Delayed {
		timer := time.NewTimer(f.delay)
		defer timer.Stop()
		select {
		case <-req.Context().Done():
			f.record(event)
			return
		case <-timer.C:
		}
	}
	capture := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	if event.Stage == "create" && envelope.TransferID != "" && envelope.TotalChunks > 0 {
		// Register the final index before releasing a successful response so
		// the subsequent commit cannot overtake fixture registration.
		capture.beforeWriteHeader = func(status int) {
			if status >= 200 && status < 300 {
				f.mu.Lock()
				if f.transfers[envelope.TransferID] == nil {
					f.transfers[envelope.TransferID] = &relayTransfer{lastIndex: envelope.TotalChunks - 1}
				}
				f.mu.Unlock()
			}
		}
	}
	f.server.ServeHTTP(capture, req)
	event.Status = capture.status
	f.record(event)
}

func (f *relayFixture) startDelay(transferID string, index int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	tr := f.transfers[transferID]
	if f.delay == 0 || tr == nil || index != tr.lastIndex || tr.delayStarted {
		return false
	}
	tr.delayStarted = true
	f.status.DelayCount++
	return true
}

func (f *relayFixture) record(event relayEvent) {
	event.EndedMs = time.Now().UnixMilli()
	f.mu.Lock()
	defer f.mu.Unlock()
	if event.Status >= 200 && event.Status < 300 {
		switch event.Stage {
		case "create":
			f.status.Creates++
		case "put":
			f.status.Puts++
		case "commit":
			f.status.Commits++
		case "ack":
			f.status.Acks++
		}
	}
	if len(f.status.Events) < 256 {
		f.status.Events = append(f.status.Events, event)
	}
}

func seed(ctx context.Context, root, derpMap, image, relay string) error {
	pngFile, err := os.Open(image)
	if err != nil {
		return errors.New("open fixture PNG")
	}
	defer func() { _ = pngFile.Close() }()
	pngBytes, err := io.ReadAll(io.LimitReader(pngFile, maxFixtureBytes+1))
	if err != nil || len(pngBytes) > maxFixtureBytes {
		return errors.New("read fixture PNG")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(pngBytes)); err != nil {
		return errors.New("invalid fixture PNG")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return errors.New("create profile root")
	}
	senderDir := filepath.Join(root, "sender")
	receiverDir := filepath.Join(root, "receiver")
	for _, dir := range []string{senderDir, receiverDir} {
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			return errors.New("seed requires fresh sender and receiver profiles")
		}
	}
	// Close both engines before publishing readiness so the launchers can open
	// the profiles and the most recent SQLite commits immediately.
	if err := seedProfiles(ctx, senderDir, receiverDir, derpMap, relay, pngBytes); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		TargetName    string `json:"target_name"`
		FixtureSHA256 string `json:"fixture_sha256"`
		FixtureBytes  int    `json:"fixture_bytes"`
	}{receiverName, fmt.Sprintf("%x", sha256.Sum256(pngBytes)), len(pngBytes)})
}

func seedProfiles(ctx context.Context, senderDir, receiverDir, derpMap, relay string, pngBytes []byte) (resultErr error) {
	sender, err := startPeer(ctx, senderDir, "Latency Sender", derpMap, relay)
	if err != nil {
		return fmt.Errorf("seed sender: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, closePeer(sender)) }()
	receiver, err := startPeer(ctx, receiverDir, receiverName, derpMap, relay)
	if err != nil {
		return fmt.Errorf("seed receiver: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, closePeer(receiver)) }()
	if err := pairProfiles(ctx, sender, receiver, relay != ""); err != nil {
		return err
	}
	handle, err := sender.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{
		MIME: engine.MimePNG, Size: int64(len(pngBytes)), Reader: bytes.NewReader(pngBytes),
	}}})
	if err != nil {
		return errors.New("import fixture PNG")
	}
	commit, err := sender.CommitContent(ctx, engineapi.CommitRequest{RequestID: "fixture-png", LeaseID: handle.LeaseID, LocalOnly: true})
	if err != nil || commit.HistoryID == "" {
		return errors.New("commit fixture PNG to sender history")
	}
	return nil
}

func startPeer(ctx context.Context, dir, name, derpMap, relay string) (*engine.Engine, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, errors.New("create fresh profile")
	}
	settings := engine.DefaultSettings()
	settings.DeviceName = name
	settings.Sync.Automatic = false
	// Prevent same-host simulators from bypassing the measured Tailcat path.
	settings.Sync.LanDirect.Enabled = false
	settings.Sync.Relay = engineapi.RelaySyncSettings{Enabled: relay != "", URL: relay}
	if err := writeJSONFile(filepath.Join(dir, "mobile-settings.json"), settings); err != nil {
		return nil, errors.New("write mobile settings")
	}
	if err := writeJSONFile(filepath.Join(dir, "mobile-telemetry.json"), false); err != nil {
		return nil, errors.New("write mobile telemetry choice")
	}
	if err := writeJSONFile(filepath.Join(dir, "mobile-setup.json"), map[string]bool{"complete": true}); err != nil {
		return nil, errors.New("write completed mobile setup state")
	}
	peer, err := engine.New(ctx, engine.Options{
		DataDir: dir, Settings: settings,
		LocalDeviceInfo: engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSiOS},
		Plugins:         []engineapi.PluginInstance{{Plugin: tailcat.NewWithOptions(tcnet.Options{DERPMapURL: derpMap}), Builtin: true}},
	})
	if err != nil {
		return nil, errors.New("open Engine")
	}
	if err := peer.Start(ctx); err != nil {
		return nil, errors.Join(errors.New("start Engine"), closePeer(peer))
	}
	return peer, nil
}

func closePeer(peer *engine.Engine) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := peer.Close(ctx); err != nil {
		return errors.New("close Engine")
	}
	return nil
}

func pairProfiles(ctx context.Context, sender, receiver *engine.Engine, relay bool) error {
	senderState, err := sender.GetState(ctx)
	if err != nil {
		return errors.New("read sender identity")
	}
	receiverState, err := receiver.GetState(ctx)
	if err != nil {
		return errors.New("read receiver identity")
	}
	var ticket string
	if err := waitFor(ctx, "export pairing ticket", func() bool {
		value, err := receiver.ExportPairingTicket(ctx)
		ticket = value.Ticket
		return err == nil && ticket != ""
	}); err != nil {
		return err
	}
	if _, err := sender.JoinByTicket(ctx, engineapi.JoinTicketRequest{RequestID: "fixture-pair", Ticket: ticket}); err != nil {
		return errors.New("join pairing ticket")
	}
	var senderView, receiverView engineapi.Device
	var senderBinding, receiverBinding engineapi.DeviceBinding
	if err := waitFor(ctx, "find pending peers on both profiles", func() bool {
		senderView, senderBinding = findPeer(ctx, sender, string(receiverState.Self.ID), "pending")
		receiverView, receiverBinding = findPeer(ctx, receiver, string(senderState.Self.ID), "pending")
		return senderBinding.ID != "" && receiverBinding.ID != ""
	}); err != nil {
		return err
	}
	if senderView.Fingerprint == "" || senderView.Fingerprint != receiverView.Fingerprint {
		return errors.New("pairing fingerprints differ")
	}
	if err := approvePeer(ctx, receiver, receiverView, receiverBinding); err != nil {
		return err
	}
	if err := approvePeer(ctx, sender, senderView, senderBinding); err != nil {
		return err
	}
	return waitFor(ctx, "connect both approved peers", func() bool {
		_, a := findPeer(ctx, sender, string(receiverState.Self.ID), "authorized")
		_, b := findPeer(ctx, receiver, string(senderState.Self.ID), "authorized")
		return a.Connection == engineapi.Connected && b.Connection == engineapi.Connected &&
			(!relay || (a.RelayRouteReady && b.RelayRouteReady))
	})
}

func findPeer(ctx context.Context, host *engine.Engine, id, bindingState string) (engineapi.Device, engineapi.DeviceBinding) {
	devices, _ := host.ListDevices(ctx)
	for _, device := range devices {
		if device.ID == id {
			for _, binding := range device.Bindings {
				if binding.State == bindingState {
					return device, binding
				}
			}
		}
	}
	return engineapi.Device{}, engineapi.DeviceBinding{}
}

func approvePeer(ctx context.Context, host *engine.Engine, peer engineapi.Device, binding engineapi.DeviceBinding) error {
	_, err := host.ApproveDevice(ctx, engineapi.ApproveDeviceRequest{
		ID: peer.ID, ExpectedRevision: peer.Revision, ExpectedFingerprint: peer.Fingerprint,
		Bindings: []engineapi.BindingRequest{{ID: binding.ID, ExpectedRevision: binding.Revision}},
	})
	if err != nil {
		return errors.New("approve pairing")
	}
	return nil
}

func waitFor(ctx context.Context, stage string, ready func() bool) error {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out: %s", stage)
		case <-ticker.C:
		}
	}
	return nil
}

func writeJSONFile(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

func inspect(ctx context.Context, root, expected string) error {
	digest, err := hex.DecodeString(expected)
	if err != nil || len(digest) != sha256.Size {
		return errors.New("invalid fixture SHA-256")
	}
	dir, err := filepath.Abs(root)
	if err != nil {
		return errors.New("resolve receiving profile")
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.Join(dir, "unic.db")}).String()
	db, err := sql.Open(sqldb.Driver, dsn+sqldb.SearchOptions)
	if err != nil {
		return errors.New("open receiver history read-only")
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT items.created_ms, parts.size, parts.inline, parts.blob
FROM clip_items AS items JOIN clip_item_parts AS parts ON items.seq = parts.item_seq
WHERE items.origin_kind = 'remote_device' AND parts.kind = 'rep' AND parts.mime = ? ORDER BY items.seq`, engine.MimePNG)
	if err != nil {
		return errors.New("query receiver history")
	}
	defer func() { _ = rows.Close() }()
	result := struct {
		Matched     int    `json:"matched"`
		SHA256      string `json:"sha256,omitempty"`
		Bytes       int64  `json:"bytes,omitempty"`
		CreatedAtMs int64  `json:"created_at_ms,omitempty"`
	}{}
	for rows.Next() {
		var createdAtMs, size int64
		var inline []byte
		var blob string
		if err := rows.Scan(&createdAtMs, &size, &inline, &blob); err != nil {
			return errors.New("read receiver history entry")
		}
		if size <= 0 || size > maxFixtureBytes {
			continue
		}
		if blob != "" {
			if filepath.Base(blob) != blob || blob == ".." {
				return errors.New("invalid receiver history blob name")
			}
			inline, err = os.ReadFile(filepath.Join(dir, "history", blob, "data"))
			if err != nil {
				return errors.New("read receiver history blob")
			}
		}
		actual := sha256.Sum256(inline)
		if int64(len(inline)) == size && bytes.Equal(actual[:], digest) {
			result.Matched++
			result.SHA256 = hex.EncodeToString(actual[:])
			result.Bytes = size
			result.CreatedAtMs = createdAtMs
		}
	}
	if rows.Err() != nil {
		return errors.New("read receiver history")
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
