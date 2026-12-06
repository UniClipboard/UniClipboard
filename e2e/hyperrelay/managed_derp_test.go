package hyperrelay

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// TestManagedDERP uses fresh daemon profiles and real Relay processes.
// Set UNIC_MANAGED_DERP_E2E_BIN to a directory with unicd, p2p-relay,
// hyper-relay, and the pinned upstream derper. Use a short TMPDIR on macOS.
func TestManagedDERP(t *testing.T) {
	bin := os.Getenv("UNIC_MANAGED_DERP_E2E_BIN")
	if bin == "" {
		t.Skip("set UNIC_MANAGED_DERP_E2E_BIN to the four built binaries")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	t.Cleanup(cancel)
	stack := startManagedRelay(ctx, t, bin)
	alpha := stack.newProfile(t, "alpha", stack.accessKey)
	beta := stack.newProfile(t, "beta", stack.accessKey)
	alphaDaemon := alpha.start(ctx, t, true)
	alphaID := alpha.ready(ctx, t)
	betaDaemon := beta.start(ctx, t, true)
	betaID := beta.ready(ctx, t)
	t.Log("PASS fresh profiles registered managed listeners without seeded Tailcat state")

	pairManagedPeers(ctx, t, alpha.client, beta.client)
	t.Run("config-redaction", func(t *testing.T) { verifyManagedRedaction(ctx, t, beta, stack.origin, stack.accessKey) })
	before := stack.packetsSent(ctx, t)
	alpha.submit(ctx, t, "forced-derp", engine.RouteP2P, engine.ReceiptStageRemoteReceived)
	firstDigest := beta.requireCommit(ctx, t, "forced-derp", alphaID)
	forwards := stack.packetsSent(ctx, t) - before
	if forwards <= 0 {
		t.Fatal("the forced route sent no DERP packets")
	}
	t.Logf("PASS forced DERP, forwarded_packets_delta=%d, receiver_sha256=%x, receipt=remote_received", forwards, firstDigest)

	betaDaemon.stop(t)
	alpha.waitConnected(ctx, t, false)
	waitManaged(ctx, t, "cleanup of any earlier hedged upload", func(context.Context) bool { return stack.objectCount() == 0 })
	alpha.submit(ctx, t, "offline-hyper", engine.RouteRelay, engine.ReceiptStageRelayStored)
	waitManaged(ctx, t, "the offline ciphertext in the S3 fixture", func(context.Context) bool { return stack.objectCount() > 0 })
	downloadsBefore, acksBefore := stack.hyperTraffic.downloads.Load(), stack.hyperTraffic.acks.Load()
	betaDaemon = beta.start(ctx, t, true)
	if beta.ready(ctx, t) != betaID {
		t.Fatal("the receiver lost its device identity on restart")
	}
	offlineDigest := beta.received(ctx, t, "offline-hyper", alphaID)
	if beta.received(ctx, t, "forced-derp", alphaID) != firstDigest {
		t.Fatal("the receiver lost its original history on restart")
	}
	waitManaged(ctx, t, "Hyper download and ACK with object deletion", func(context.Context) bool {
		return stack.objectCount() == 0 && stack.hyperTraffic.downloads.Load() > downloadsBefore && stack.hyperTraffic.acks.Load() == acksBefore+1
	})
	t.Logf("PASS offline Hyper, receiver_sha256=%x, download_grants=%d, acks=1, sender_while_offline=relay_stored, ack_cleanup=verified, identity_and_history=preserved",
		offlineDigest, stack.hyperTraffic.downloads.Load()-downloadsBefore)

	t.Run("wrong-access-key", func(t *testing.T) {
		rejected := stack.newProfile(t, "rejected", hex.EncodeToString(randomBytes(t, 32)))
		rejected.start(ctx, t, true)
		waitManaged(ctx, t, "the sanitized authentication rejection", func(probe context.Context) bool {
			state, err := rejected.client.Status(probe)
			return err == nil && state.DERP != nil && state.DERP.EffectiveMode == "unavailable" &&
				state.DERP.EnrollmentState == "failed" && state.DERP.ErrorCode == "unauthorized"
		})
		if _, err := rejected.client.ExportTicket(ctx); err == nil {
			t.Fatal("failed managed DERP enrollment published a pairing ticket")
		}
		t.Log("PASS a fresh profile reports unauthorized enrollment and publishes no pairing ticket")
	})

	t.Run("legacy-discovery-404", func(t *testing.T) {
		betaDaemon.stop(t)
		stack.legacyDiscovery.Store(true)
		t.Cleanup(func() { stack.legacyDiscovery.Store(false) })
		verifyLegacyDiscovery(ctx, t, stack, alpha, beta, alphaID, betaID)
	})

	t.Run("direct", func(t *testing.T) {
		alphaDaemon.stop(t)
		betaDaemon.stop(t)
		alpha.start(ctx, t, false)
		beta.start(ctx, t, false)
		if alpha.ready(ctx, t) != alphaID || beta.ready(ctx, t) != betaID {
			t.Fatal("a profile changed identity when restarting for direct delivery")
		}
		alpha.waitConnected(ctx, t, true)
		beta.waitConnected(ctx, t, true)
		alpha.submit(ctx, t, "direct-warmup", engine.RouteP2P, engine.ReceiptStageRemoteReceived)
		beta.requireCommit(ctx, t, "direct-warmup", alphaID)
		stack.derper.stop(t)
		alpha.submit(ctx, t, "direct-udp", engine.RouteP2P, engine.ReceiptStageRemoteReceived)
		digest := beta.requireCommit(ctx, t, "direct-udp", alphaID)
		t.Logf("PASS direct UDP with the only DERP listener stopped, receiver_sha256=%x, receipt=remote_received", digest)
	})
}

type managedRelay struct {
	bin             string
	dir             string
	origin          string
	certificate     string
	accessKey       string
	derpURL         string
	http            *http.Client
	storage         *objectFixture
	derper          *managedProcess
	hyperTraffic    *managedHyperTraffic
	legacyDiscovery *atomic.Bool
	discoveryFault  *managedDiscoveryFault
}

type managedDiscoveryFault struct {
	unavailable atomic.Bool
	rejected    atomic.Int64
}

type managedHyperTraffic struct {
	downloads atomic.Int64
	acks      atomic.Int64
}

func (traffic *managedHyperTraffic) observe(resp *http.Response) error {
	path := resp.Request.URL.Path
	switch {
	case resp.StatusCode == http.StatusOK && resp.Request.Method == http.MethodGet && strings.Contains(path, "/chunks/"):
		traffic.downloads.Add(1)
	case resp.StatusCode == http.StatusNoContent && resp.Request.Method == http.MethodPost && strings.HasSuffix(path, "/ack"):
		traffic.acks.Add(1)
	}
	return nil
}

func startManagedRelay(ctx context.Context, t *testing.T, bin string) *managedRelay {
	t.Helper()
	dir := t.TempDir()
	cert, keyFile := managedCertificate(t, dir)
	pair, err := tls.LoadX509KeyPair(cert, keyFile)
	require(t, "load the loopback TLS key pair", err)
	pem, err := os.ReadFile(cert)
	require(t, "read the loopback trust anchor", err)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("load the loopback trust anchor")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}

	apiAddr := managedAddress(t)
	callbackAddr := managedAddress(t)
	hyperAddr := managedAddress(t)
	derpAddr := managedAddress(t)
	derpPort := managedPort(t, derpAddr)
	stun, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require(t, "reserve a loopback STUN port", err)
	stunPort := managedPort(t, stun.LocalAddr().String())
	require(t, "release the loopback STUN port", stun.Close())

	mux := http.NewServeMux()
	admissionProxy := managedProxy(t, apiAddr)
	mux.Handle("/v1/p2p/", admissionProxy)
	hyperTraffic := &managedHyperTraffic{}
	hyperProxy := managedProxy(t, hyperAddr)
	hyperProxy.ModifyResponse = hyperTraffic.observe
	legacyDiscovery := &atomic.Bool{}
	discoveryFault := &managedDiscoveryFault{}
	mux.HandleFunc("/v1/relay/discovery", func(w http.ResponseWriter, r *http.Request) {
		if discoveryFault.unavailable.Load() {
			discoveryFault.rejected.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if legacyDiscovery.Load() {
			hyperProxy.ServeHTTP(w, r)
			return
		}
		admissionProxy.ServeHTTP(w, r)
	})
	mux.Handle("/", hyperProxy)
	ingress := httptest.NewUnstartedServer(mux)
	ingress.Config.ErrorLog = log.New(io.Discard, "", 0)
	ingress.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	ingress.StartTLS()
	t.Cleanup(ingress.Close)
	origin := "https://localhost:" + managedPort(t, ingress.Listener.Addr().String())
	derpURL := "https://localhost:" + derpPort
	accessKey := hex.EncodeToString(randomBytes(t, 32))
	stateDir := filepath.Join(dir, "state")
	require(t, "create the DERP admission data directory", os.Mkdir(stateDir, 0o700))
	admission := launchManagedProcess(ctx, t, filepath.Join(bin, "p2p-relay"), []string{
		"P2P_ADDR=" + apiAddr, "P2P_CALLBACK_ADDR=" + callbackAddr, "P2P_ORIGIN=" + origin,
		"P2P_STATE_DIR=" + stateDir, "P2P_DERP_HOSTNAME=localhost", "P2P_DERP_PORT=" + derpPort,
		"P2P_STUN_PORT=" + stunPort, "RELAY_ACCESS_KEY=" + accessKey,
	})
	admission.waitHTTP(ctx, t, client, "http://"+apiAddr+"/healthz", "admission readiness")
	derper := launchManagedProcess(ctx, t, filepath.Join(bin, "derper"), []string{},
		"-a="+derpAddr, "-hostname=localhost", "-http-port=-1", "-certmode=manual", "-certdir="+dir,
		"-c="+filepath.Join(dir, "derper.key"), "-stun-port="+stunPort,
		"-verify-client-url=http://"+callbackAddr+"/admit", "-verify-client-url-fail-open=false")
	derper.waitHTTP(ctx, t, client, derpURL+"/derp/probe", "DERP TLS readiness")
	storage := &objectFixture{objects: make(map[string][]byte)}
	s3 := httptest.NewServer(storage)
	t.Cleanup(s3.Close)
	hyper := launchManagedProcess(ctx, t, filepath.Join(bin, "hyper-relay"), []string{
		"HYPER_ADDR=" + hyperAddr, "HYPER_ORIGIN=" + origin, "RELAY_ACCESS_KEY=" + accessKey,
		"S3_ENDPOINT=" + s3.URL, "S3_REGION=us-east-1", "S3_BUCKET=managed-derp-e2e",
		"S3_ACCESS_KEY_ID=managed-derp-e2e", "S3_SECRET_ACCESS_KEY=" + hex.EncodeToString(randomBytes(t, 32)),
		"S3_FORCE_PATH_STYLE=true",
	})
	hyper.waitHTTP(ctx, t, client, origin+"/healthz", "same-origin Hyper TLS readiness")
	t.Log("PASS loopback HTTPS ingress, independent Hyper and admission processes, pinned upstream derper")
	return &managedRelay{
		bin: bin, dir: dir, origin: origin, certificate: cert, accessKey: accessKey, derpURL: derpURL,
		http: client, storage: storage, derper: derper, hyperTraffic: hyperTraffic, legacyDiscovery: legacyDiscovery,
		discoveryFault: discoveryFault,
	}
}

func managedCertificate(t *testing.T, dir string) (cert, key string) {
	t.Helper()
	cert = filepath.Join(dir, "localhost.crt")
	key = filepath.Join(dir, "localhost.key")
	cmd := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
		"-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1",
		"-out", cert, "-keyout", key)
	require(t, "issue a temporary loopback certificate", cmd.Run())
	return cert, key
}

func managedAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require(t, "reserve a loopback TCP address", err)
	addr := l.Addr().String()
	require(t, "release a loopback TCP address", l.Close())
	return addr
}

func managedPort(t *testing.T, addr string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	require(t, "read the fixture port", err)
	return port
}

func managedProxy(t *testing.T, addr string) *httputil.ReverseProxy {
	t.Helper()
	u, err := url.Parse("http://" + addr)
	require(t, "configure a loopback upstream", err)
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusServiceUnavailable) }
	return proxy
}

func (stack *managedRelay) packetsSent(ctx context.Context, t *testing.T) int64 {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stack.derpURL+"/debug/vars", http.NoBody)
	require(t, "build the private DERP counter request", err)
	resp, err := stack.http.Do(req)
	require(t, "read the private DERP counters", err)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the private DERP counters returned HTTP %d", resp.StatusCode)
	}
	var vars struct {
		DERP struct {
			PacketsSent int64 `json:"packets_sent"`
		} `json:"derp"`
	}
	require(t, "decode the DERP counters", json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&vars))
	return vars.DERP.PacketsSent
}

func (stack *managedRelay) objectCount() int {
	stack.storage.mu.Lock()
	defer stack.storage.mu.Unlock()
	return len(stack.storage.objects)
}

type managedProfile struct {
	bin, home, socket, certificate string
	client                         *api.Client
}

func (stack *managedRelay) newProfile(t *testing.T, name, key string) managedProfile {
	t.Helper()
	home := filepath.Join(stack.dir, name)
	socket := filepath.Join(stack.dir, name+".sock")
	require(t, "create an isolated daemon data directory", os.Mkdir(home, 0o700))
	config := managedProfileTOML(name, stack.origin, key)
	require(t, "write the isolated managed DERP configuration", os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600))
	return managedProfile{bin: filepath.Join(stack.bin, "unicd"), home: home, socket: socket, certificate: stack.certificate, client: api.NewClient(socket)}
}

func managedProfileTOML(name, origin, key string) string {
	config := fmt.Sprintf("device_name=%q\n[telemetry]\nenabled=false\n[sync.relay]\nenabled=true\nmanaged_derp=true\nurl=%q\n", name, origin)
	if key != "" {
		config += fmt.Sprintf("access_key=%q\n", key)
	}
	return config
}

func (profile managedProfile) start(ctx context.Context, t *testing.T, forceDERP bool) *managedProcess {
	t.Helper()
	return launchManagedProcess(ctx, t, profile.bin, []string{
		"HOME=" + profile.home, "UNIC_HOME=" + profile.home, "UNIC_SOCK=" + profile.socket,
		"SSL_CERT_FILE=" + profile.certificate, "GODEBUG=x509sslcertoverrideplatform=1", "IN_TS_TEST=true",
		"TS_DEBUG_NEVER_DIRECT_UDP=" + strconv.FormatBool(forceDERP), "GORACE=atexit_sleep_ms=0",
	})
}

func (profile managedProfile) ready(ctx context.Context, t *testing.T) string {
	t.Helper()
	var state api.Status
	defer func() {
		if t.Failed() && state.DERP != nil {
			t.Logf("last DERP state: mode=%s enrollment=%s migration=%s error=%s", state.DERP.EffectiveMode,
				state.DERP.EnrollmentState, state.DERP.MigrationState, state.DERP.ErrorCode)
		}
	}()
	waitManaged(ctx, t, "registered managed DERP state and daemon readiness", func(probe context.Context) bool {
		var err error
		state, err = profile.client.Status(probe)
		return err == nil && state.ID != "" && state.DERP != nil &&
			state.DERP.EffectiveMode == "managed" && state.DERP.EnrollmentState == "registered" &&
			state.DERP.MigrationState == "none" && state.DERP.ErrorCode == ""
	})
	return state.ID
}

func pairManagedPeers(ctx context.Context, t *testing.T, alpha, beta *api.Client) {
	t.Helper()
	ticket, err := alpha.ExportTicket(ctx)
	require(t, "export the approved pairing fixture", err)
	_, err = beta.Pair(ctx, ticket)
	require(t, "join the pairing fixture", err)
	for _, client := range []*api.Client{alpha, beta} {
		var pending []api.PendingPeer
		waitManaged(ctx, t, "pending explicit pairing approval", func(probe context.Context) bool {
			var err error
			pending, err = client.Pending(probe)
			return err == nil && len(pending) == 1
		})
		peer := pending[0]
		_, err = client.Approve(ctx, peer.ID, api.Approval{Fingerprint: peer.Fingerprint, Revision: peer.Revision, Bindings: peer.Bindings})
		require(t, "approve the exact pending binding", err)
	}
	for _, client := range []*api.Client{alpha, beta} {
		managedProfile{client: client}.waitConnected(ctx, t, true)
	}
}

func (profile managedProfile) waitConnected(ctx context.Context, t *testing.T, connected bool) {
	t.Helper()
	waitManaged(ctx, t, "the required connectivity state for the paired peer", func(probe context.Context) bool {
		state, err := profile.client.Status(probe)
		return err == nil && len(state.Peers) == 1 && state.Peers[0].Connected == connected
	})
}

func managedPayload(caseName string) string {
	return "synthetic managed DERP transfer for " + caseName
}

func (profile managedProfile) submit(ctx context.Context, t *testing.T, caseName string, route engine.TransportRoute, receipt engine.ReceiptStage) {
	t.Helper()
	result, err := profile.client.Submit(ctx, api.SubmitInput{RequestID: caseName, Snapshot: clip.Snapshot{
		Parts: []clip.Part{{Format: clip.Text, Data: []byte(managedPayload(caseName))}},
	}})
	require(t, "submit the synthetic fixture", err)
	if result.OperationID == "" {
		t.Fatalf("no send operation for %s", caseName)
	}
	var status engine.TargetStatus
	waitManaged(ctx, t, "a terminal delivery result for "+caseName, func(probe context.Context) bool {
		op, err := profile.client.Operation(probe, string(result.OperationID))
		if err != nil || !op.Done() || len(op.Targets) != 1 {
			return false
		}
		status = op.Targets[0]
		return true
	})
	if status.State != engine.TargetSent || status.ReceiptStage != receipt || status.TransportRoute != route {
		t.Fatalf("unexpected delivery result for %s: state=%s receipt=%s route=%s", caseName, status.State, status.ReceiptStage, status.TransportRoute)
	}
}

func (profile managedProfile) received(ctx context.Context, t *testing.T, caseName, senderID string) [32]byte {
	t.Helper()
	var digest [32]byte
	waitManaged(ctx, t, "durably stored receiver content for "+caseName, func(probe context.Context) bool {
		var found bool
		digest, found = profile.historyDigest(probe, caseName, senderID)
		return found
	})
	return digest
}

func (profile managedProfile) requireCommit(ctx context.Context, t *testing.T, caseName, senderID string) [32]byte {
	t.Helper()
	digest, found := profile.historyDigest(ctx, caseName, senderID)
	if !found {
		t.Fatalf("remote_received preceded verified receiver history for %s", caseName)
	}
	return digest
}

func (profile managedProfile) historyDigest(ctx context.Context, caseName, senderID string) ([32]byte, bool) {
	want := sha256.Sum256([]byte(managedPayload(caseName)))
	history, err := profile.client.ListHistory(ctx, "", "")
	if err != nil {
		return [32]byte{}, false
	}
	for _, item := range history.Items {
		if item.Origin != "remote_device" || item.DeviceID != senderID {
			continue
		}
		h := sha256.New()
		if err := profile.client.CopyHistoryContent(ctx, item.ID, 0, h); err != nil {
			continue
		}
		var digest [32]byte
		copy(digest[:], h.Sum(nil))
		if digest == want {
			return digest, true
		}
	}
	return [32]byte{}, false
}

type managedProcess struct {
	name string
	cmd  *exec.Cmd
	done chan struct{}
	err  error
	once sync.Once
}

func launchManagedProcess(ctx context.Context, t *testing.T, binary string, env []string, args ...string) *managedProcess {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	proc := &managedProcess{name: filepath.Base(binary), cmd: cmd, done: make(chan struct{})}
	require(t, "start "+proc.name, cmd.Start())
	go func() {
		defer close(proc.done)
		proc.err = cmd.Wait()
	}()
	t.Cleanup(func() { proc.stop(t) })
	return proc
}

func (proc *managedProcess) stop(t *testing.T) {
	t.Helper()
	proc.once.Do(func() {
		select {
		case <-proc.done:
			if proc.err != nil && !t.Failed() {
				t.Errorf("%s exited unexpectedly: %s", proc.name, safeError(proc.err))
			}
			return
		default:
		}
		_ = proc.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-proc.done:
		case <-time.After(5 * time.Second):
			_ = proc.cmd.Process.Kill()
			<-proc.done
			t.Errorf("%s graceful stop deadline exceeded", proc.name)
		}
	})
}

func (proc *managedProcess) waitHTTP(ctx context.Context, t *testing.T, client *http.Client, target, condition string) {
	t.Helper()
	waitManaged(ctx, t, condition, func(probe context.Context) bool {
		select {
		case <-proc.done:
			t.Fatalf("%s exited before readiness: %s", proc.name, safeError(proc.err))
		default:
		}
		req, err := http.NewRequestWithContext(probe, http.MethodGet, target, http.NoBody)
		require(t, "create the readiness probe", err)
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
}

func waitManaged(ctx context.Context, t *testing.T, condition string, check func(context.Context) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !check(ctx) {
		select {
		case <-ctx.Done():
			t.Fatalf("deadline exceeded waiting for %s", condition)
		case <-ticker.C:
		}
	}
}
