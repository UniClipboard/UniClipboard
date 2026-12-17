package discovery

import (
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const service = "_uniclip._tcp.local."

type announcement struct {
	instance, host string
	address        netip.AddrPort
	pairing        bool
}

func randomName() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (a announcement) packet(ttl uint32) ([]byte, error) {
	name := dnsmessage.MustNewName(a.instance + "." + service)
	target := dnsmessage.MustNewName(a.host + ".local.")
	record := func(n dnsmessage.Name, body dnsmessage.ResourceBody) dnsmessage.Resource {
		return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: n, Class: dnsmessage.ClassINET, TTL: ttl}, Body: body}
	}
	txt := "p=0"
	if a.pairing {
		txt = "p=1"
	}
	ip := a.address.Addr()
	var address dnsmessage.ResourceBody
	if ip.Is4() {
		address = &dnsmessage.AResource{A: ip.As4()}
	} else {
		address = &dnsmessage.AAAAResource{AAAA: ip.As16()}
	}
	msg := dnsmessage.Message{
		Response: true, Authoritative: true,
		Answers: []dnsmessage.Resource{record(dnsmessage.MustNewName(service), &dnsmessage.PTRResource{PTR: name})},
		Additionals: []dnsmessage.Resource{
			record(name, &dnsmessage.SRVResource{Port: a.address.Port(), Target: target}),
			record(name, &dnsmessage.TXTResource{TXT: []string{"v=1", txt}}),
			record(target, address),
		},
	}
	return msg.Pack()
}

func opaque(name dnsmessage.Name, suffix string) string {
	v, ok := strings.CutSuffix(name.String(), "."+suffix)
	if !ok || len(v) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(v); err != nil {
		return ""
	}
	return v
}

// Accept only a complete self-contained service bundle. Do not use system DNS
// to fill gaps or combine address records from unrelated responses.
func readBundle(msg *dnsmessage.Message, own string) (Event, bool) {
	if !msg.Response || msg.RCode != 0 || msg.Truncated || len(msg.Answers) != 1 {
		return Event{}, false
	}
	ptr := msg.Answers[0]
	body, ok := ptr.Body.(*dnsmessage.PTRResource)
	if !ok || ptr.Header.Name.String() != service {
		return Event{}, false
	}
	id := opaque(body.PTR, service)
	if id == "" || id == own {
		return Event{}, false
	}
	e := Event{Handle: id}
	if ptr.Header.TTL == 0 {
		e.Withdraw = true
		return e, true
	}
	if len(msg.Additionals) != 3 {
		return Event{}, false
	}
	var host dnsmessage.Name
	var port uint16
	var ip netip.Addr
	var addressName dnsmessage.Name
	var version bool
	ttl := ptr.Header.TTL
	for _, r := range msg.Additionals {
		ttl = min(ttl, r.Header.TTL)
		switch v := r.Body.(type) {
		case *dnsmessage.SRVResource:
			if r.Header.Name != body.PTR || opaque(v.Target, "local.") == "" {
				return Event{}, false
			}
			host, port = v.Target, v.Port
		case *dnsmessage.TXTResource:
			version = r.Header.Name == body.PTR && slices.Contains(v.TXT, "v=1")
			if slices.Contains(v.TXT, "p=1") {
				e.Instance = id
			}
		case *dnsmessage.AResource:
			addressName, ip = r.Header.Name, netip.AddrFrom4(v.A)
		case *dnsmessage.AAAAResource:
			addressName, ip = r.Header.Name, netip.AddrFrom16(v.AAAA)
		}
	}
	e.Address = netip.AddrPortFrom(ip, port)
	e.Expires = time.Now().Add(time.Duration(ttl) * time.Second)
	return e, version && port != 0 && host == addressName && ip.IsValid()
}
