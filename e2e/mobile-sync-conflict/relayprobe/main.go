// relayprobe forwards local E2E requests to unic-relay and counts completed
// acknowledgements. It never logs request paths, bodies, or credentials.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:0", "loopback address")
	upstream := flag.String("upstream", "", "loopback unic-relay origin")
	flag.Parse()
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || host != "127.0.0.1" {
		log.Fatal("listen on IPv4 loopback")
	}
	target, err := url.Parse(*upstream)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.Port() == "" {
		log.Fatal("specify a loopback HTTP relay with a port")
	}
	var acknowledgements atomic.Uint64
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(response *http.Response) error {
		request := response.Request
		if response.StatusCode/100 == 2 && request.Method == http.MethodPost &&
			strings.HasPrefix(request.URL.Path, "/v1/relay/mailboxes/") &&
			strings.HasSuffix(request.URL.Path, "/ack") {
			acknowledgements.Add(1)
		}
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /fixture/status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]uint64{"acknowledgements": acknowledgements.Load()})
	})
	mux.Handle("/", proxy)
	server := http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
