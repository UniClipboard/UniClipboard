package discovery

import (
	"encoding/hex"
	"errors"
	"math/bits"
	"net/netip"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/unix"
)

// A resolve and its local address query share their browser's connection.
// The callback reference identifies the exact operation, including when
// the same instance is removed and later reappears.
type bonjourPeer struct {
	resolve, query uintptr
	host           string
	refreshAt      time.Time
	port           uint16
	pairing        bool
}

func browseReply(_ uintptr, flags, index uint32, code int32, name, _, _ *byte, parent uintptr) {
	r := activeBonjour(parent)
	if r == nil {
		return
	}
	if code != 0 {
		r.failure = bonjourError(code)
		return
	}
	if index != r.index {
		return
	}
	id := unix.BytePtrToString(name)
	if !bonjourLabel(id) || id == r.mdns.Instance() {
		return
	}
	if flags&dnsAdd == 0 {
		r.remove(id)
		return
	}
	if r.services[id] != nil || len(r.services) >= maxObservations {
		return
	}
	ref := r.parent
	code = r.api.resolve(&ref, dnsShareConnection, index, id, serviceType, "local.", r.api.resolveReply, parent)
	if code != 0 {
		r.failure = bonjourError(code)
		return
	}
	r.services[id] = &bonjourPeer{resolve: ref}
}

func bonjourLabel(label string) bool {
	if len(label) != 32 {
		return false
	}
	_, err := hex.DecodeString(label)
	return err == nil
}

func (r *bonjourRun) remove(id string) {
	if p := r.services[id]; p != nil {
		delete(r.services, id)
		if p.query != 0 {
			r.api.release(p.query)
		}
		r.api.release(p.resolve)
		r.emit(Event{Handle: id, Withdraw: true})
	}
}

func (r *bonjourRun) peer(ref uintptr, code int32) (string, *bonjourPeer) {
	for id, p := range r.services {
		if ref != p.resolve && ref != p.query {
			continue
		}
		if code == 0 {
			return id, p
		}
		if err := bonjourError(code); errors.Is(err, os.ErrPermission) {
			r.failure = err
		}
		r.remove(id)
		break
	}
	return "", nil
}

func resolveReply(ref uintptr, _, index uint32, code int32, _, host *byte, port, size uint16, data *byte, parent uintptr) {
	r := activeBonjour(parent)
	if r == nil {
		return
	}
	id, p := r.peer(ref, code)
	if p == nil || p.resolve != ref {
		return
	}
	target := unix.BytePtrToString(host)
	label, local := strings.CutSuffix(target, ".local.")
	if index != r.index || port == 0 || !local || !bonjourLabel(label) || size != 8 || data == nil {
		r.remove(id)
		return
	}
	// DNS-SD TXT strings are length-prefixed. Accept exactly the two
	// fields recognized by the portable decoder, in either order.
	txt := unsafe.Slice(data, int(size))
	v, flag := string(txt[:4]), string(txt[4:])
	if flag == "\x03v=1" {
		v, flag = flag, v
	}
	if v != "\x03v=1" || flag != "\x03p=0" && flag != "\x03p=1" {
		r.remove(id)
		return
	}
	pairing := flag == "\x03p=1"
	port = bits.ReverseBytes16(port)
	if p.query != 0 {
		if p.port == port && p.host == target && p.pairing == pairing {
			return
		}
		r.emit(Event{Handle: id, Withdraw: true})
	}
	p.port, p.host, p.pairing = port, target, pairing
	r.lookup(p)
}

func (r *bonjourRun) lookup(p *bonjourPeer) {
	if p.query != 0 {
		r.api.release(p.query)
		p.query = 0
	}
	p.refreshAt = time.Time{}
	kind := dnsmessage.TypeA
	if r.mdns.Endpoint.Addr().Is6() {
		kind = dnsmessage.TypeAAAA
	}
	query := r.parent
	code := r.api.query(&query, dnsShareConnection, r.index, p.host, uint16(kind), uint16(dnsmessage.ClassINET), r.api.addressReply, r.parent)
	if code != 0 {
		r.failure = bonjourError(code)
		return
	}
	p.query = query
}

// Bonjour reports changes, not a heartbeat. Requery live addresses
// before the Engine hint expires. Only a fresh reply can extend a hint.
// A publisher or a browser with no live address sleeps indefinitely.
func (r *bonjourRun) nextQuery() int {
	var next time.Time
	now := time.Now()
	for _, p := range r.services {
		if p.refreshAt.IsZero() {
			continue
		}
		if !p.refreshAt.After(now) {
			r.lookup(p)
			continue
		}
		if next.IsZero() || p.refreshAt.Before(next) {
			next = p.refreshAt
		}
	}
	if next.IsZero() {
		return -1
	}
	return 1 + int(next.Sub(now)/time.Millisecond)
}

func addressReply(ref uintptr, flags, index uint32, code int32, _ *byte, kind, class, size uint16, data *byte, ttl uint32, parent uintptr) {
	r := activeBonjour(parent)
	if r == nil {
		return
	}
	id, p := r.peer(ref, code)
	if p == nil || p.query != ref || index != r.index {
		return
	}
	if flags&dnsAdd == 0 || ttl == 0 {
		p.refreshAt = time.Time{}
		r.emit(Event{Handle: id, Withdraw: true})
		return
	}
	v4 := kind == uint16(dnsmessage.TypeA) && size == 4
	v6 := kind == uint16(dnsmessage.TypeAAAA) && size == 16
	if class != uint16(dnsmessage.ClassINET) || data == nil || !v4 && !v6 {
		return
	}
	addr, ok := netip.AddrFromSlice(unsafe.Slice(data, int(size)))
	if !ok || addr.Is4() != r.mdns.Endpoint.Addr().Is4() {
		return
	}
	endpoint := netip.AddrPortFrom(addr, p.port)
	if endpoint == r.mdns.Endpoint {
		return
	}
	lifetime := min(time.Duration(ttl)*time.Second, maxLifetime)
	now := time.Now()
	p.refreshAt = now.Add(lifetime / 2)
	e := Event{Handle: id, Address: endpoint, Expires: now.Add(lifetime)}
	if p.pairing {
		e.Instance = id
	}
	r.emit(e)
}
