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

const serviceType = "_uniclip._tcp"
const service = serviceType + ".local."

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

// Each browser has its own bounded cache. Never merge records from two
// senders or extend a component TTL when another record is refreshed.
type recordKey struct {
	sender netip.Addr
	name   string
	kind   dnsmessage.Type
}
type record struct {
	expires time.Time
	host    string
	port    uint16
	pairing bool
	ip      netip.Addr
}
type resolver map[recordKey]record

func component(r *dnsmessage.Resource) (string, record) {
	if r.Header.Class&0x7fff != dnsmessage.ClassINET {
		return "", record{}
	}
	switch v := r.Body.(type) {
	case *dnsmessage.PTRResource:
		if r.Header.Name.String() == service {
			return opaque(v.PTR, service), record{}
		}
	case *dnsmessage.SRVResource:
		if host := opaque(v.Target, "local."); v.Port != 0 && host != "" {
			return opaque(r.Header.Name, service), record{host: host, port: v.Port}
		}
	case *dnsmessage.TXTResource:
		pair := slices.Contains(v.TXT, "p=1")
		if len(v.TXT) == 2 && slices.Contains(v.TXT, "v=1") && (pair || slices.Contains(v.TXT, "p=0")) {
			return opaque(r.Header.Name, service), record{pairing: pair}
		}
	case *dnsmessage.AResource:
		return opaque(r.Header.Name, "local."), record{ip: netip.AddrFrom4(v.A)}
	case *dnsmessage.AAAAResource:
		ip := netip.AddrFrom16(v.AAAA)
		if !ip.Is4In6() {
			return opaque(r.Header.Name, "local."), record{ip: ip}
		}
	}
	return "", record{}
}

func (cache *resolver) accept(msg *dnsmessage.Message, src netip.Addr, own string, send func(Event)) {
	if !msg.Response || msg.RCode != 0 || msg.Truncated || msg.OpCode != 0 {
		return
	}
	now := time.Now()
	var changed []recordKey
	for _, section := range [][]dnsmessage.Resource{msg.Answers, msg.Additionals} {
		for i := range section {
			r := &section[i]
			id, v := component(r)
			if id == "" || id == own {
				continue
			}
			if len(changed) == 0 {
				cache.prune(now)
			}
			key := recordKey{src, id, r.Header.Type}
			if r.Header.TTL == 0 {
				if _, ok := (*cache)[key]; !ok {
					continue
				}
				delete(*cache, key)
				if key.kind == dnsmessage.TypePTR {
					send(Event{Handle: id, Withdraw: true})
				}
			} else {
				if _, ok := (*cache)[key]; !ok && len(*cache) >= 4*maxObservations {
					continue
				}
				v.expires = now.Add(min(time.Duration(r.Header.TTL)*time.Second, maxLifetime))
				(*cache)[key] = v
			}
			changed = append(changed, key)
		}
	}
	if len(changed) == 0 {
		return
	}
	cache.publish(src, own, changed, send)
}

func (cache resolver) publish(src netip.Addr, own string, changed []recordKey, send func(Event)) {
	for k, ptr := range cache {
		if k.sender != src || k.kind != dnsmessage.TypePTR || k.name == own {
			continue
		}
		sk, tk := recordKey{src, k.name, dnsmessage.TypeSRV}, recordKey{src, k.name, dnsmessage.TypeTXT}
		srv, txt := cache[sk], cache[tk]
		ak := recordKey{src, srv.host, dnsmessage.TypeA}
		if src.Is6() {
			ak.kind = dnsmessage.TypeAAAA
		}
		if !slices.Contains(changed, k) && !slices.Contains(changed, sk) && !slices.Contains(changed, tk) && !slices.Contains(changed, ak) {
			continue
		}
		addr := cache[ak]
		if srv.port == 0 || txt.expires.IsZero() || !addr.ip.IsValid() {
			send(Event{Handle: k.name, Withdraw: true})
			continue
		}
		e := Event{Handle: k.name, Address: netip.AddrPortFrom(addr.ip, srv.port), Expires: ptr.expires}
		for _, until := range []time.Time{srv.expires, txt.expires, addr.expires} {
			if until.Before(e.Expires) {
				e.Expires = until
			}
		}
		if txt.pairing {
			e.Instance = k.name
		}
		send(e)
	}
}

func (cache *resolver) prune(now time.Time) {
	if *cache == nil {
		*cache = make(resolver)
	}
	for k, item := range *cache {
		if !now.Before(item.expires) {
			delete(*cache, k)
		}
	}
}
