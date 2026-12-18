package testderp

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"

	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

type Server struct {
	derpSrv *derpserver.Server
	tlsSrv  *httptest.Server
	mapSrv  *httptest.Server
}

func Start() (*Server, error) {
	relay := derpserver.New(key.NewNode(), func(string, ...any) {})
	tlsSrv := httptest.NewUnstartedServer(derpserver.Handler(relay))
	tlsSrv.Config.ErrorLog = log.New(io.Discard, "", 0)
	tlsSrv.StartTLS()
	tcpAddr, ok := tlsSrv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		tlsSrv.Close()
		_ = relay.Close()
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
	return &Server{derpSrv: relay, tlsSrv: tlsSrv, mapSrv: mapSrv}, nil
}

func (server *Server) URL() string {
	return server.mapSrv.URL
}

func (server *Server) Close() {
	server.mapSrv.Close()
	_ = server.derpSrv.Close()
	server.tlsSrv.Close()
}
