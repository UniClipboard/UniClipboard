// Command derp runs an isolated local Tailcat DERP relay and DERPMap HTTP
// server bound to a host bridge IPv4 address for mobile-to-desktop E2E runs.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"expvar"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

type readyFile struct {
	HostIP    string `json:"host_ip"`
	DERPPort  int    `json:"derp_port"`
	MapPort   int    `json:"map_port"`
	MapURL    string `json:"map_url"`
	HealthURL string `json:"health_url"`
	PID       int    `json:"pid"`
}

func selfSignedCert(ip net.IP) (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: ip.String()},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{ip},
		DNSNames:     []string{ip.String(), "localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}, nil
}

func main() {
	hostIP := flag.String("host-ip", "127.0.0.1", "private IPv4 address to bind")
	readyPath := flag.String("ready", "", "path to write JSON readiness info")
	flag.Parse()

	ip := net.ParseIP(*hostIP)
	if ip == nil || ip.To4() == nil {
		log.Fatalf("invalid IPv4 address: %q", *hostIP)
	}
	if *readyPath == "" {
		log.Fatal("--ready is required")
	}

	cert, err := selfSignedCert(ip)
	if err != nil {
		log.Fatalf("generate cert: %v", err)
	}

	derp := derpserver.New(key.NewNode(), func(string, ...any) {})
	defer func() { _ = derp.Close() }()

	derpLn, err := net.Listen("tcp", net.JoinHostPort(*hostIP, "0"))
	if err != nil {
		log.Fatalf("listen derp: %v", err)
	}
	defer func() { _ = derpLn.Close() }()
	derpPort := derpLn.Addr().(*net.TCPAddr).Port

	derpTLS := tls.NewListener(derpLn, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	derpSrv := &http.Server{
		Handler:  derpserver.Handler(derp),
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() {
		_ = derpSrv.Serve(derpTLS)
	}()

	dm := &tailcfg.DERPMap{
		Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{
			1: {
				RegionID:   1,
				RegionCode: "local",
				RegionName: "Local E2E DERP",
				Nodes: []*tailcfg.DERPNode{{
					Name:             "1a",
					RegionID:         1,
					HostName:         *hostIP,
					IPv4:             *hostIP,
					IPv6:             "none",
					DERPPort:         derpPort,
					STUNPort:         -1,
					InsecureForTests: true,
				}},
			},
		},
	}
	mapBytes, err := json.Marshal(dm)
	if err != nil {
		log.Fatalf("marshal derp map: %v", err)
	}

	mapLn, err := net.Listen("tcp", net.JoinHostPort(*hostIP, "0"))
	if err != nil {
		log.Fatalf("listen map: %v", err)
	}
	defer func() { _ = mapLn.Close() }()
	mapPort := mapLn.Addr().(*net.TCPAddr).Port

	mux := http.NewServeMux()
	if ip.IsLoopback() {
		stats := derp.ExpVar(false).(interface{ Get(string) expvar.Var })
		mux.HandleFunc("/d5-bytes", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, stats.Get("bytes_sent").String())
		})
	}
	mux.HandleFunc("/derpmap.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(mapBytes)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mapSrv := &http.Server{
		Handler:  mux,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() {
		_ = mapSrv.Serve(mapLn)
	}()

	ready := readyFile{
		HostIP:    *hostIP,
		DERPPort:  derpPort,
		MapPort:   mapPort,
		MapURL:    fmt.Sprintf("http://%s:%d/derpmap.json", *hostIP, mapPort),
		HealthURL: fmt.Sprintf("http://%s:%d/health", *hostIP, mapPort),
		PID:       os.Getpid(),
	}
	raw, err := json.MarshalIndent(ready, "", "  ")
	if err != nil {
		log.Fatalf("marshal ready: %v", err)
	}
	tmp := *readyPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Fatalf("write ready: %v", err)
	}
	if err := os.Rename(tmp, *readyPath); err != nil {
		log.Fatalf("rename ready: %v", err)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	_ = mapSrv.Close()
	_ = derpSrv.Close()
}
