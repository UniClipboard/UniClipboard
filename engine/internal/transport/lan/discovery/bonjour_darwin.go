package discovery

import (
	"context"
	"errors"
	"math/bits"
	"net"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/uniclipboard/unic/internal/landirect"
)

// One connection per independently cancellable browser or publication.
// The native parent owns the service, record and all outstanding searches.
type bonjourRun struct {
	api                        *dnsServiceAPI
	parent                     uintptr
	mdns                       *MDNS
	index                      uint32
	emit                       func(Event)
	failure                    error
	services                   map[string]*bonjourPeer
	addressReady, serviceReady bool
}

func (m *MDNS) runPlatform(ctx context.Context, publish func(Event)) (err error) {
	// The isolated loopback adapter has no DNS-SD interface. Never publish
	// loopback fixtures on the host's physical network.
	if m.Interface == nil || m.Interface.Flags&net.FlagLoopback != 0 {
		return m.run(ctx, publish)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !m.Authorized && !time.Now().Before(m.PairUntil) {
		return nil
	}
	stage := "advertise"
	if publish != nil {
		stage = "native_browse"
	}
	defer func() { logFailure(ctx, m.logger, stage, m.Endpoint.Addr(), err) }()
	if m.Interface.Index <= 0 {
		return landirect.ErrEndpointUnavailable
	}
	return m.runBonjour(ctx, publish)
}

func (m *MDNS) runBonjour(ctx context.Context, publish func(Event)) error {
	api, err := dnsServices()
	if err != nil {
		return err
	}
	if publish == nil {
		defer func() { m.mu.Lock(); m.current = announcement{}; m.mu.Unlock() }()
	}
	for ctx.Err() == nil {
		now := time.Now()
		until := m.PairUntil
		if !until.After(now) {
			if !m.Authorized {
				return nil
			}
			until = time.Time{}
		}
		if publish == nil && (until.IsZero() || until.After(now.Add(15*time.Minute))) {
			until = now.Add(15 * time.Minute)
		}
		run := &bonjourRun{api: api, mdns: m, index: uint32(m.Interface.Index), emit: publish}
		err = run.serve(ctx, until)
		if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return err
		}
		// Rotate both labels or switch to paired-only publication. The
		// previous parent is already retired, including its address record.
	}
	return ctx.Err()
}

func (r *bonjourRun) serve(ctx context.Context, until time.Time) error {
	if !until.IsZero() {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, until)
		defer stop()
	}
	if err := bonjourError(r.api.create(&r.parent)); err != nil {
		return err
	}
	bonjourRuns.Store(r.parent, r)
	// Forget the callback context before the native allocator can reuse
	// the parent address for a concurrent run.
	defer r.api.release(r.parent)
	defer bonjourRuns.Delete(r.parent)
	if r.emit == nil {
		if err := r.register(); err != nil {
			return err
		}
	} else {
		r.services = make(map[string]*bonjourPeer)
		ref := r.parent
		if err := bonjourError(r.api.browse(&ref, dnsShareConnection, r.index, serviceType, "local.", r.api.browseReply, r.parent)); err != nil {
			return err
		}
		r.mdns.traceBonjour("native_browse", "browsing")
	}
	return r.process(ctx)
}

func (r *bonjourRun) register() error {
	a := r.mdns.rotate(time.Now().Before(r.mdns.PairUntil))
	host := a.host + ".local."
	addr := a.address.Addr()
	kind := dnsmessage.TypeA
	if addr.Is6() {
		kind = dnsmessage.TypeAAAA
	}
	var record uintptr
	data := addr.AsSlice()
	code := r.api.registerRecord(r.parent, &record, dnsUnique, r.index, host, uint16(kind), uint16(dnsmessage.ClassINET), uint16(len(data)), &data[0], 120, r.api.recordReply, r.parent)
	if code != 0 {
		return bonjourError(code)
	}
	// Submit both registrations together. Waiting for two successive probe
	// cycles would consume the mobile startup window.
	ref := r.parent
	txt := []byte("\x03v=1\x03p=0")
	if a.pairing {
		txt[7] = '1'
	}
	return bonjourError(r.api.register(&ref, dnsShareConnection|dnsNoAutoRename, r.index, a.instance, serviceType, "local.", host, bits.ReverseBytes16(a.address.Port()), uint16(len(txt)), &txt[0], r.api.serviceReply, r.parent))
}

func recordReply(_, _ uintptr, _ uint32, code int32, parent uintptr) {
	if r := activeBonjour(parent); r != nil {
		r.addressReady = code == 0
		r.registration(code)
	}
}

func serviceReply(_ uintptr, _ uint32, code int32, _, _, _ *byte, parent uintptr) {
	if r := activeBonjour(parent); r != nil {
		r.serviceReady = code == 0
		r.registration(code)
	}
}

func (r *bonjourRun) registration(code int32) {
	if code != 0 {
		r.failure = bonjourError(code)
		return
	}
	if r.addressReady && r.serviceReady {
		r.mdns.traceBonjour("advertise", "registered")
	}
}

func (m *MDNS) traceBonjour(stage, reason string) {
	if m.logger == nil {
		return
	}
	family := "ipv4"
	if m.Endpoint.Addr().Is6() {
		family = "ipv6"
	}
	m.logger.Debug("sync.lan_discovery", "stage", stage, "family", family, "reason", reason)
}
