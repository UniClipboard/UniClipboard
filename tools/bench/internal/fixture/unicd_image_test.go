package fixture

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"testing"

	"tailscale.com/tailcfg"
)

func TestStartLoopbackDERP(t *testing.T) {
	derp, err := StartLoopbackDERP()
	if err != nil {
		t.Fatalf("StartLoopbackDERP: %v", err)
	}
	defer derp.Close()

	resp, err := http.Get(derp.URL())
	if err != nil {
		t.Fatalf("GET %s: %v", derp.URL(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP %d", resp.StatusCode)
	}
	var dm tailcfg.DERPMap
	if err := json.NewDecoder(resp.Body).Decode(&dm); err != nil {
		t.Fatalf("decode DERPMap: %v", err)
	}
	region := dm.Regions[1]
	if region == nil || len(region.Nodes) != 1 {
		t.Fatalf("unexpected DERPMap regions: %+v", dm.Regions)
	}
	node := region.Nodes[0]
	if node.IPv4 != "127.0.0.1" || !node.InsecureForTests || node.DERPPort <= 0 {
		t.Fatalf("unexpected DERP node: %+v", node)
	}
}

func TestDeterministicImagePNG(t *testing.T) {
	rawA1, sumA1, err := DeterministicImagePNG(0, 64, 48)
	if err != nil {
		t.Fatalf("DeterministicImagePNG(0): %v", err)
	}
	rawA2, sumA2, err := DeterministicImagePNG(0, 64, 48)
	if err != nil {
		t.Fatalf("DeterministicImagePNG(0) repeat: %v", err)
	}
	if sumA1 != sumA2 || !bytes.Equal(rawA1, rawA2) {
		t.Fatal("DeterministicImagePNG is not deterministic")
	}
	_, sumB, err := DeterministicImagePNG(1, 64, 48)
	if err != nil {
		t.Fatalf("DeterministicImagePNG(1): %v", err)
	}
	if sumA1 == sumB {
		t.Fatal("distinct indices produced identical PNG digests")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(rawA1))
	if err != nil {
		t.Fatalf("png.DecodeConfig: %v", err)
	}
	if cfg.Width != 64 || cfg.Height != 48 {
		t.Fatalf("dimensions = %dx%d, want 64x48", cfg.Width, cfg.Height)
	}
}
