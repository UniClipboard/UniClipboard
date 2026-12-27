package discovery

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"

	"github.com/uniclipboard/unic/internal/landirect"
)

// Public dns_sd.h ABI. The shipped macOS service builds without cgo.
// iOS links the same libSystem APIs into the mobile framework.
const (
	dnsAdd             = 0x2
	dnsNoAutoRename    = 0x8
	dnsUnique          = 0x20
	dnsShareConnection = 0x4000
)

// Record data and TXT are C pointers. On Apple arm64 both arguments are
// stack-passed, so a Go slice header would shift the callback and context.
type dnsServiceAPI struct {
	create         func(*uintptr) int32
	sockFD         func(uintptr) int32
	process        func(uintptr) int32
	release        func(uintptr)
	registerRecord func(uintptr, *uintptr, uint32, uint32, string, uint16, uint16, uint16, *byte, uint32, uintptr, uintptr) int32
	register       func(*uintptr, uint32, uint32, string, string, string, string, uint16, uint16, *byte, uintptr, uintptr) int32
	browse         func(*uintptr, uint32, uint32, string, string, uintptr, uintptr) int32
	resolve        func(*uintptr, uint32, uint32, string, string, string, uintptr, uintptr) int32
	query          func(*uintptr, uint32, uint32, string, uint16, uint16, uintptr, uintptr) int32

	recordReply, serviceReply, browseReply, resolveReply, addressReply uintptr
}

// Each callback trampoline lives for the process lifetime. Allocate it once,
// never per peer, generation or registration.
var dnsServices = sync.OnceValues(func() (*dnsServiceAPI, error) {
	api := &dnsServiceAPI{}
	for name, fn := range map[string]any{
		"DNSServiceCreateConnection": &api.create,
		"DNSServiceRefSockFD":        &api.sockFD,
		"DNSServiceProcessResult":    &api.process,
		"DNSServiceRefDeallocate":    &api.release,
		"DNSServiceRegisterRecord":   &api.registerRecord,
		"DNSServiceRegister":         &api.register,
		"DNSServiceBrowse":           &api.browse,
		"DNSServiceResolve":          &api.resolve,
		"DNSServiceQueryRecord":      &api.query,
	} {
		symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return nil, errors.ErrUnsupported
		}
		purego.RegisterFunc(fn, symbol)
	}
	api.recordReply = purego.NewCallback(recordReply)
	api.serviceReply = purego.NewCallback(serviceReply)
	api.browseReply = purego.NewCallback(browseReply)
	api.resolveReply = purego.NewCallback(resolveReply)
	api.addressReply = purego.NewCallback(addressReply)
	return api, nil
})

func bonjourError(code int32) error {
	if code == 0 {
		return nil
	}
	// NoAuth, PolicyDenied and NotPermitted require an external wake.
	return &landirect.NativeDiscoveryError{Code: code, Denied: code == -65555 || code == -65570 || code == -65571}
}

// The context passed to DNS-SD is the native parent reference. No Go
// pointer crosses the call boundary. Only ProcessResult runs callbacks.
var bonjourRuns sync.Map

func activeBonjour(parent uintptr) *bonjourRun {
	v, _ := bonjourRuns.Load(parent)
	r, _ := v.(*bonjourRun)
	return r
}

// Sleep until DNS-SD has work or the owner cancels. The cancellation hook
// can only interrupt poll. The owner releases all refs after callbacks return.
func (r *bonjourRun) process(ctx context.Context) error {
	fd := r.api.sockFD(r.parent)
	if fd < 0 {
		return landirect.ErrEndpointUnavailable
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = rd.Close() }()
	defer func() { _ = wr.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = wr.Close() })
	defer stop()
	fds := []unix.PollFd{{Fd: fd, Events: unix.POLLIN}, {Fd: int32(rd.Fd()), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		timeout := r.nextQuery()
		if r.failure != nil {
			return r.failure
		}
		n, err := unix.Poll(fds, timeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return landirect.ErrEndpointUnavailable
		}
		if err := bonjourError(r.api.process(r.parent)); err != nil {
			return err
		}
		if r.failure != nil {
			return r.failure
		}
	}
	return ctx.Err()
}
