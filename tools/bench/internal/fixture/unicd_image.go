package fixture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

const (
	// UnicdImageCount is the number of deterministic images submitted in the
	// unicd-image and unicd-image-paired benchmark scenarios.
	UnicdImageCount = 6
	// UnicdImageWidth and UnicdImageHeight match the 1536x1536 PNG workload.
	UnicdImageWidth  = 1536
	UnicdImageHeight = 1536
)

// LoopbackDERP hosts an isolated in-process DERP server and DERPMap HTTP
// endpoint on 127.0.0.1 so paired unicd benchmarks never touch external relays.
type LoopbackDERP struct {
	derpSrv *derpserver.Server
	tlsSrv  *httptest.Server
	mapSrv  *httptest.Server
}

// StartLoopbackDERP starts a local loopback DERP server and DERPMap endpoint.
func StartLoopbackDERP() (*LoopbackDERP, error) {
	d := derpserver.New(key.NewNode(), func(string, ...any) {})
	tlsSrv := httptest.NewUnstartedServer(derpserver.Handler(d))
	// net/http includes peer addresses in handshake diagnostics.
	tlsSrv.Config.ErrorLog = log.New(io.Discard, "", 0)
	tlsSrv.StartTLS()
	tcpAddr, ok := tlsSrv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		tlsSrv.Close()
		_ = d.Close()
		return nil, errors.New("unexpected DERP listener address type")
	}
	regions := map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{
		1: {
			RegionID:   1,
			RegionCode: "lab",
			RegionName: "Local",
			Nodes: []*tailcfg.DERPNode{{
				Name:             "1a",
				RegionID:         1,
				HostName:         "127.0.0.1",
				IPv4:             "127.0.0.1",
				IPv6:             "none",
				DERPPort:         tcpAddr.Port,
				STUNPort:         -1,
				InsecureForTests: true,
			}},
		},
	}
	mapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(tailcfg.DERPMap{Regions: regions})
	}))
	return &LoopbackDERP{
		derpSrv: d,
		tlsSrv:  tlsSrv,
		mapSrv:  mapSrv,
	}, nil
}

// URL returns the local HTTP URL serving the DERPMap JSON.
func (d *LoopbackDERP) URL() string {
	if d == nil || d.mapSrv == nil {
		return ""
	}
	return d.mapSrv.URL
}

// Close shuts down the DERPMap HTTP server and DERP TLS server.
func (d *LoopbackDERP) Close() {
	if d == nil {
		return
	}
	if d.mapSrv != nil {
		d.mapSrv.Close()
	}
	if d.tlsSrv != nil {
		d.tlsSrv.Close()
	}
	if d.derpSrv != nil {
		_ = d.derpSrv.Close()
	}
}

// DeterministicImagePNG generates a reproducible incompressible RGB PNG image
// of width x height pixels along with its SHA-256 digest.
func DeterministicImagePNG(index, width, height int) ([]byte, [32]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, [32]byte{}, fmt.Errorf("invalid image dimensions %dx%d", width, height)
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	rng := rand.New(rand.NewPCG(uint64(700+index), 0x9e3779b97f4a7c15))
	pix := img.Pix
	for i := 0; i < len(pix); i += 4 {
		v := rng.Uint32()
		pix[i] = byte(v)
		pix[i+1] = byte(v >> 8)
		pix[i+2] = byte(v >> 16)
		pix[i+3] = 255
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, [32]byte{}, fmt.Errorf("encode png: %w", err)
	}
	raw := buf.Bytes()
	return raw, sha256.Sum256(raw), nil
}

// SyncProfileOptions configures an isolated unicd profile with loopback DERP
// sync and default Smart Preview enabled (telemetry disabled).
type SyncProfileOptions struct {
	HomeDir    string
	UnicBin    string
	UnicdBin   string
	DeviceName string
	DERPMapURL string
	ExtraEnv   []string
}

// InitSyncProfile creates a fresh isolated UNIC_HOME via `unic init --fresh`,
// writes a benchmark config.toml with sync pointed at DERPMapURL and telemetry
// disabled, and strips external relay/cloud/GC overrides from the environment.
func InitSyncProfile(ctx context.Context, opts SyncProfileOptions) (*Profile, error) {
	if opts.UnicBin == "" {
		return nil, errors.New("UnicBin is required")
	}
	if opts.DERPMapURL == "" {
		return nil, errors.New("DERPMapURL is required")
	}
	homeDir := opts.HomeDir
	ownsDir := false
	if homeDir == "" {
		base := ""
		if runtime.GOOS == "darwin" {
			if st, err := os.Stat("/tmp"); err == nil && st.IsDir() {
				base = "/tmp"
			}
		}
		dir, err := os.MkdirTemp(base, "ub-img-")
		if err != nil {
			return nil, fmt.Errorf("create temp UNIC_HOME: %w", err)
		}
		homeDir = dir
		ownsDir = true
	} else {
		if err := os.MkdirAll(homeDir, 0o700); err != nil {
			return nil, fmt.Errorf("create UNIC_HOME: %w", err)
		}
	}
	absHome, err := filepath.Abs(homeDir)
	if err != nil {
		if ownsDir {
			_ = os.RemoveAll(homeDir)
		}
		return nil, fmt.Errorf("resolve UNIC_HOME: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(absHome); err == nil {
		absHome = resolved
	}
	sockPath := filepath.Join(absHome, "unic.sock")
	if runtime.GOOS == "darwin" && len(sockPath) >= 100 {
		if ownsDir {
			_ = os.RemoveAll(absHome)
		}
		return nil, fmt.Errorf("socket path %q (%d bytes) risks exceeding macOS 104-byte AF_UNIX limit", sockPath, len(sockPath))
	}

	extraEnv := append([]string{"UNIC_RENDEZVOUS_URL=http://127.0.0.1:1"}, opts.ExtraEnv...)
	p := &Profile{
		HomeDir:      absHome,
		DiscoveryDir: absHome + "-disc",
		SocketPath:   sockPath,
		ConfigPath:   filepath.Join(absHome, "config.toml"),
		UnicBin:      opts.UnicBin,
		UnicdBin:     opts.UnicdBin,
		ExtraEnv:     extraEnv,
		StripEnvKeys: []string{"GOMAXPROCS", "GODEBUG", "GOGC", "GOMEMLIMIT", "UNIC_RELAY_URL", "UNIC_CLOUD_URL"},
		ownsDir:      ownsDir,
	}
	for _, sub := range []string{
		p.DiscoveryDir,
		filepath.Join(p.DiscoveryDir, "roaming"),
		filepath.Join(p.DiscoveryDir, "local"),
		filepath.Join(p.DiscoveryDir, "config"),
		filepath.Join(p.DiscoveryDir, "data"),
		filepath.Join(p.DiscoveryDir, "cache"),
	} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			_ = p.Cleanup()
			return nil, fmt.Errorf("create discovery dir %s: %w", sub, err)
		}
	}

	if _, err := p.runUnic(ctx, nil, "init", "--fresh"); err != nil {
		_ = p.Cleanup()
		return nil, fmt.Errorf("unic init --fresh: %w", err)
	}

	var cfg bytes.Buffer
	if opts.DeviceName != "" {
		fmt.Fprintf(&cfg, "device_name = %q\n", opts.DeviceName)
	}
	fmt.Fprintf(&cfg, "[telemetry]\nenabled = false\n[sync]\nenabled = true\nderp_map_url = %q\n", opts.DERPMapURL)
	if err := os.WriteFile(p.ConfigPath, cfg.Bytes(), 0o600); err != nil {
		_ = p.Cleanup()
		return nil, fmt.Errorf("write config.toml: %w", err)
	}
	return p, nil
}

// HTTPClient returns an HTTP client bound to this profile's local Unix socket.
func (p *Profile) HTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(dctx, "unix", p.SocketPath)
			},
		},
	}
}
