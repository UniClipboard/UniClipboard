package tcnet

import (
	"context"
	"errors"
	"math"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/wgengine/filter"

	"github.com/uniclipboard/unic/internal/managedderp"
	"github.com/uniclipboard/unic/internal/session"
)

const endpointProbePort uint16 = 7778

var (
	ErrEndpointUnavailable = errors.New("candidate endpoint is unavailable")
	ErrEndpointBusy        = errors.New("candidate endpoint preparation is in progress")
	ErrEndpointConflict    = errors.New("candidate endpoint conflicts with the current transition")
	ErrEndpointUnchanged   = errors.New("candidate endpoint equals the active endpoint")
	ErrEndpointOverlap     = errors.New("candidate and active DERP endpoints overlap")
)

type EndpointCandidate = session.EndpointCandidate

type endpointPreparation uint8

const (
	prepareManagedEndpoint endpointPreparation = iota
	prepareRecoveryEndpoint
	restoreEndpoint
)

type probeEndpoint struct {
	EndpointCandidate
	server          *tailcat.Server
	stop            context.CancelFunc
	probe           *endpointListener
	business        *endpointListener
	enrollmentError string
}

func (p *probeEndpoint) close() error {
	p.stop()
	return p.server.Close()
}

type endpointListener struct {
	net.Listener
	closed atomic.Bool
}

func (ln *endpointListener) Close() error {
	if ln.closed.CompareAndSwap(false, true) {
		return ln.Listener.Close()
	}
	return nil
}

// PrepareManagedDERP starts an isolated probe listener on the configured
// managed relay while the active endpoint continues serving the sync port.
// A previously reserved candidate with the same address and authority retains
// its generation after a restart.
func (t *Transport) PrepareManagedDERP(ctx context.Context) (EndpointCandidate, error) {
	return t.openEndpointCandidate(ctx, prepareManagedEndpoint)
}

// PrepareEndpointRecovery reserves a candidate for the dedicated recovery
// proof. It does not start ordinary migration for other connected peers.
func (t *Transport) PrepareEndpointRecovery(ctx context.Context) (EndpointCandidate, error) {
	return t.openEndpointCandidate(ctx, prepareRecoveryEndpoint)
}

func (t *Transport) openEndpointCandidate(ctx context.Context, mode endpointPreparation) (EndpointCandidate, error) {
	if err := ctx.Err(); err != nil {
		return EndpointCandidate{}, err
	}
	restoring := mode == restoreEndpoint
	t.statusMu.Lock()
	if restoring && t.creds.ActiveEndpoint == nil && t.creds.PreparedEndpoint == nil {
		t.statusMu.Unlock()
		return EndpointCandidate{}, nil
	}
	if !t.statusReady || t.statusClosed || t.opts.DiscoverManagedDERP == nil {
		t.statusMu.Unlock()
		return EndpointCandidate{}, ErrEndpointUnavailable
	}
	if t.candidateDone != nil {
		t.statusMu.Unlock()
		return EndpointCandidate{}, ErrEndpointBusy
	}
	if t.canReuseEndpointProbeLocked(restoring) {
		candidate, err := t.reopenEndpointProbeLocked(ctx, mode)
		t.statusMu.Unlock()
		return candidate, err
	}
	done := make(chan struct{})
	previous := t.derpStatusLocked()
	t.candidateDone = done
	active, saved, candidate := t.srv, t.creds, t.candidate
	t.statusMu.Unlock()
	defer func() {
		t.statusMu.Lock()
		t.candidateDone = nil
		close(done)
		t.notifyDERPStatus(previous)
	}()

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	stop := context.AfterFunc(t.startCtx, cancel)
	defer stop()
	return t.prepareEndpoint(ctx, active, saved, candidate, mode)
}

func (t *Transport) canReuseEndpointProbeLocked(restoring bool) bool {
	if t.candidate == nil {
		return false
	}
	if restoring {
		return true
	}
	if prepared := t.creds.PreparedEndpoint; prepared != nil {
		return prepared.Address == t.candidate.Address && t.creds.EndpointGeneration == t.candidate.Generation
	}
	return t.creds.ActiveEndpoint != nil && t.creds.ActiveEndpoint.Address == t.candidate.Address
}

func (t *Transport) reopenEndpointProbeLocked(ctx context.Context, mode endpointPreparation) (EndpointCandidate, error) {
	candidate, err := t.candidate.ensureProbeListener(ctx)
	if err != nil || mode == restoreEndpoint {
		return candidate, err
	}
	saved := t.creds
	if prepared := saved.PreparedEndpoint; prepared != nil {
		if mode == prepareManagedEndpoint && prepared.RecoveryOnly {
			converted := *prepared
			converted.RecoveryOnly = false
			saved.PreparedEndpoint = &converted
			if err := t.saveEndpointLocked(saved); err != nil {
				return EndpointCandidate{}, err
			}
		}
		candidate.RecoveryOnly = saved.PreparedEndpoint.RecoveryOnly
	} else if saved.ActiveEndpoint != nil {
		candidate.Generation = saved.ActiveEndpoint.Generation
		candidate.Committed = true
		candidate.RecoveryOnly = false
	}
	return candidate, nil
}

func (t *Transport) prepareEndpoint(ctx context.Context, active *tailcat.Server, saved credentials, existing *probeEndpoint, mode endpointPreparation) (EndpointCandidate, error) {
	managed, err := t.opts.DiscoverManagedDERP(ctx)
	if err != nil {
		return EndpointCandidate{}, err
	}
	if managed == nil {
		return EndpointCandidate{}, ErrEndpointUnavailable
	}
	region := managed.Region()
	proposed := preparedEndpoint{Address: addressWithRegion(active, region), Origin: managed.Origin(), RecoveryOnly: mode == prepareRecoveryEndpoint}
	if saved.ManagedDERPOrigin != "" && saved.ManagedDERPOrigin != proposed.Origin {
		return EndpointCandidate{}, ErrEndpointConflict
	}
	if proposed.Address == saved.Addr && proposed.Origin == saved.ManagedDERPOrigin {
		return EndpointCandidate{}, ErrEndpointUnchanged
	}
	if existing != nil && existing.Address != proposed.Address {
		return EndpointCandidate{}, ErrEndpointConflict
	}
	generation, err := selectEndpointGeneration(&saved, proposed, mode == restoreEndpoint)
	if err != nil {
		return EndpointCandidate{}, err
	}
	allowRetiredName := mode == prepareRecoveryEndpoint || mode == restoreEndpoint
	if err := separateDERPEndpoints(ctx, active.Region, region, allowRetiredName); err != nil {
		return EndpointCandidate{}, err
	}
	if existing != nil {
		return t.reuseEndpointProbe(ctx, saved, existing, generation)
	}
	candidate, err := startEndpointProbe(ctx, active, managed, region)
	if err != nil {
		return EndpointCandidate{}, err
	}
	if string(candidate.server.TailcatAddr()) != proposed.Address {
		_ = candidate.server.Close()
		return EndpointCandidate{}, ErrEndpointConflict
	}
	candidate.Address = proposed.Address
	candidate.Generation = generation
	candidate.RecoveryOnly = saved.PreparedEndpoint != nil && saved.PreparedEndpoint.RecoveryOnly
	if err := t.publishEndpointProbe(ctx, saved, candidate, managed); err != nil {
		_ = candidate.server.Close()
		return EndpointCandidate{}, err
	}
	return candidate.EndpointCandidate, nil
}

func addressWithRegion(server *tailcat.Server, region *tailcfg.DERPRegion) string {
	ci := tailcat.ConnInfo{
		ServerPublic:      tailcat.NodePublic{NodePublic: server.Key.Public()},
		ServerDiscoPublic: tailcat.DiscoPublicForNode(server.Key),
		PresharedKey:      server.PresharedKey, Region: []*tailcfg.DERPRegion{region},
	}
	return string(ci.Addr())
}

func selectEndpointGeneration(saved *credentials, proposed preparedEndpoint, restoring bool) (int64, error) {
	if saved.RetainedEndpoint != nil && !saved.RetainedEndpoint.sameRoute(proposed) {
		return 0, ErrEndpointConflict
	}
	if restoring {
		record, _ := saved.endpointToRestore()
		if record.Generation <= 0 || record.Generation > saved.EndpointGeneration {
			return 0, ErrEndpointConflict
		}
		if saved.RetainedEndpoint == nil && !record.sameRoute(proposed) {
			return 0, ErrEndpointConflict
		}
		return record.Generation, nil
	}
	return reserveEndpointGeneration(saved, proposed)
}

func (saved credentials) endpointToRestore() (endpointRecord, bool) {
	if saved.PreparedEndpoint != nil {
		return endpointRecord{preparedEndpoint: *saved.PreparedEndpoint, Generation: saved.EndpointGeneration}, false
	}
	if saved.ActiveEndpoint != nil {
		return *saved.ActiveEndpoint, true
	}
	return endpointRecord{}, false
}

func reserveEndpointGeneration(saved *credentials, proposed preparedEndpoint) (int64, error) {
	if saved.PreparedEndpoint != nil {
		if saved.EndpointGeneration == 0 || !saved.PreparedEndpoint.sameRoute(proposed) {
			return 0, ErrEndpointConflict
		}
		if saved.PreparedEndpoint.RecoveryOnly && !proposed.RecoveryOnly {
			saved.PreparedEndpoint = &proposed
		}
		return saved.EndpointGeneration, nil
	}
	if saved.EndpointGeneration == math.MaxInt64 {
		return 0, ErrEndpointConflict
	}
	saved.EndpointGeneration++
	saved.PreparedEndpoint = &proposed
	return saved.EndpointGeneration, nil
}

func (t *Transport) reuseEndpointProbe(ctx context.Context, saved credentials, existing *probeEndpoint, generation int64) (EndpointCandidate, error) {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if !t.statusReady || t.statusClosed || ctx.Err() != nil {
		return EndpointCandidate{}, ErrEndpointUnavailable
	}
	candidate, err := existing.ensureProbeListener(ctx)
	if err != nil {
		return EndpointCandidate{}, err
	}
	if err := t.saveEndpointLocked(saved); err != nil {
		return EndpointCandidate{}, err
	}
	candidate.Generation = generation
	candidate.RecoveryOnly = saved.PreparedEndpoint != nil && saved.PreparedEndpoint.RecoveryOnly
	existing.EndpointCandidate = candidate
	return candidate, nil
}

func startEndpointProbe(ctx context.Context, active *tailcat.Server, managed *managedderp.Client, region *tailcfg.DERPRegion) (*probeEndpoint, error) {
	if err := managed.Enroll(ctx, active.Key.Public(), managedderp.RoleListener); err != nil {
		return nil, err
	}
	server := &tailcat.Server{
		Key: active.Key, PresharedKey: active.PresharedKey, Logf: active.Logf, Region: region,
		ServedTCPPorts: []filter.PortRange{{First: endpointProbePort, Last: endpointProbePort}},
		ServedUDPPorts: []filter.PortRange{},
	}
	candidate := &probeEndpoint{server: server}
	if _, err := candidate.ensureProbeListener(ctx); err != nil {
		_ = server.Close()
		return nil, err
	}
	return candidate, nil
}

func (p *probeEndpoint) ensureProbeListener(ctx context.Context) (EndpointCandidate, error) {
	if p.probe == nil || p.probe.closed.Load() {
		listener, err := listenEndpointPort(ctx, p.server, endpointProbePort)
		if err != nil {
			return EndpointCandidate{}, err
		}
		p.probe = listener
		p.Listener = p.probe
	}
	return p.EndpointCandidate, nil
}

func listenEndpointPort(ctx context.Context, server *tailcat.Server, port uint16) (*endpointListener, error) {
	listener, err := server.Listen(ctx, "tcp", ":"+strconv.Itoa(int(port)))
	if err != nil {
		return nil, ErrEndpointUnavailable
	}
	return &endpointListener{Listener: listener}, nil
}

func (t *Transport) publishEndpointProbe(ctx context.Context, saved credentials, candidate *probeEndpoint, managed *managedderp.Client) error {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if t.statusClosed || t.startCtx.Err() != nil || ctx.Err() != nil {
		return ErrEndpointUnavailable
	}
	if err := t.saveEndpointLocked(saved); err != nil {
		return err
	}
	maintainCtx, stop := context.WithCancel(t.startCtx)
	candidate.stop = stop
	t.candidate = candidate
	if t.managed == nil || !t.managed.MatchesRegion(managed.Region()) {
		t.managed = managed
	}
	if t.derpStatus.EffectiveMode != "managed" {
		t.derpStatus.EnrollmentState = "registered"
		t.derpStatus.ErrorCode = ""
	}
	go managed.Maintain(maintainCtx, candidate.server.Key.Public(), managedderp.RoleListener, func(err error) {
		t.reportCandidateEnrollment(candidate, err)
	})
	return nil
}

func (t *Transport) saveEndpointLocked(saved credentials) error {
	if t.creds == saved {
		return nil
	}
	if err := saveCredentials(t.dir, saved); err != nil {
		return ErrEndpointUnavailable
	}
	t.creds = saved
	return nil
}

func (t *Transport) reportCandidateEnrollment(candidate *probeEndpoint, err error) {
	t.statusMu.Lock()
	if t.statusClosed || t.candidate != candidate {
		t.statusMu.Unlock()
		return
	}
	previous := t.derpStatusLocked()
	candidate.enrollmentError = managedderp.Code(err)
	t.notifyDERPStatus(previous)
}

// CommitEndpointCandidate enables sync on the already-probed endpoint and
// records its generation atomically. The original sync listener stays up.
func (t *Transport) CommitEndpointCandidate(generation int64) (net.Listener, error) {
	t.statusMu.Lock()
	if !t.statusReady || t.statusClosed || t.startCtx.Err() != nil {
		t.statusMu.Unlock()
		return nil, ErrEndpointUnavailable
	}
	previous := t.derpStatusLocked()
	defer t.notifyDERPStatus(previous)
	saved, err := activateEndpoint(t.creds, generation)
	if err != nil {
		return nil, err
	}
	if saved.ActiveEndpoint.Address == saved.Addr {
		if saved != t.creds && (t.rollbackProbe == nil || t.rollbackProbe.closed.Load()) {
			return nil, ErrEndpointUnavailable
		}
		return nil, t.saveEndpointLocked(saved)
	}
	return t.enableEndpointBusinessLocked(saved)
}

func (t *Transport) enableEndpointBusinessLocked(saved credentials) (net.Listener, error) {
	candidate := t.candidate
	if candidate == nil || saved.RetainedEndpoint == nil || candidate.Address != saved.RetainedEndpoint.Address {
		return nil, ErrEndpointUnavailable
	}
	listener := candidate.business
	if listener != nil && !listener.closed.Load() {
		if err := t.saveEndpointLocked(saved); err != nil {
			return nil, err
		}
		return listener, nil
	}
	listener, err := listenEndpointPort(t.startCtx, candidate.server, Port)
	if err != nil {
		return nil, err
	}
	if err := t.saveEndpointLocked(saved); err != nil {
		_ = listener.Close()
		return nil, err
	}
	candidate.business = listener
	return listener, nil
}

func activateEndpoint(saved credentials, generation int64) (credentials, error) {
	if generation <= 0 {
		return credentials{}, ErrEndpointConflict
	}
	if saved.ActiveEndpoint != nil && saved.ActiveEndpoint.Generation == generation {
		return saved, nil
	}
	if saved.PreparedEndpoint == nil || saved.EndpointGeneration != generation {
		return credentials{}, ErrEndpointConflict
	}
	proposed := *saved.PreparedEndpoint
	proposed.RecoveryOnly = false
	if proposed.Address != saved.Addr {
		saved.RetainedEndpoint = &proposed
	}
	saved.ActiveEndpoint = &endpointRecord{preparedEndpoint: proposed, Generation: generation}
	saved.PreparedEndpoint = nil
	return saved, nil
}

// RestoreEndpointCandidate resumes a prepared or activated probe. A prepared
// migration cannot open a new sync listener. A retained sync listener from an
// earlier commit may still need restoring for peers using that endpoint.
func (t *Transport) RestoreEndpointCandidate(ctx context.Context) (EndpointCandidate, net.Listener, error) {
	t.statusMu.Lock()
	record, committed := t.creds.endpointToRestore()
	rollback, err := t.restoreEndpointOnPrimaryLocked(ctx, record, committed)
	discoveryDisabled := t.opts.DiscoverManagedDERP == nil
	t.statusMu.Unlock()
	if err != nil || record.Generation == 0 {
		return EndpointCandidate{}, nil, err
	}
	if discoveryDisabled && rollback.Committed {
		return rollback, nil, nil
	}

	candidate, err := t.openEndpointCandidate(ctx, restoreEndpoint)
	return t.finishEndpointRestore(ctx, record, committed, rollback, candidate, err)
}

func (t *Transport) finishEndpointRestore(ctx context.Context, record endpointRecord, committed bool, rollback, candidate EndpointCandidate, restoreErr error) (EndpointCandidate, net.Listener, error) {
	t.statusMu.Lock()
	previous := t.derpStatusLocked()
	defer t.notifyDERPStatus(previous)
	current, currentCommitted := t.creds.endpointToRestore()
	if t.statusClosed || ctx.Err() != nil || current != record || currentCommitted != committed {
		return EndpointCandidate{}, nil, ErrEndpointUnavailable
	}
	var listener net.Listener
	if restoreErr == nil && t.creds.RetainedEndpoint != nil {
		listener, restoreErr = t.enableEndpointBusinessLocked(t.creds)
	}
	if restoreErr != nil {
		if t.derpStatus.EffectiveMode != "managed" {
			t.derpStatus.EnrollmentState = "failed"
			t.derpStatus.ErrorCode = managedderp.Code(restoreErr)
		}
		if rollback.Generation != 0 {
			rollback.RestorePending = true
			return rollback, nil, nil
		}
		return EndpointCandidate{}, nil, restoreErr
	}
	if rollback.Generation != 0 {
		rollback.BusinessAddress = candidate.Address
		return rollback, listener, nil
	}
	candidate.Generation = record.Generation
	candidate.Committed = committed
	candidate.RecoveryOnly = record.RecoveryOnly && !committed
	return candidate, listener, nil
}

func (t *Transport) restoreEndpointOnPrimaryLocked(ctx context.Context, record endpointRecord, committed bool) (EndpointCandidate, error) {
	if record.Generation == 0 || record.Address != t.creds.Addr {
		return EndpointCandidate{}, nil
	}
	if !t.statusReady || t.statusClosed || ctx.Err() != nil {
		return EndpointCandidate{}, ErrEndpointUnavailable
	}
	rollback, err := t.rollbackCandidateLocked(ctx, record.Generation)
	rollback.Committed = committed
	return rollback, err
}

// PrepareEndpointRollback reserves the next generation on the previous endpoint.
// The previous business listener already exists, so only a probe is opened.
func (t *Transport) PrepareEndpointRollback(ctx context.Context) (EndpointCandidate, error) {
	t.statusMu.Lock()
	previous := t.derpStatusLocked()
	defer t.notifyDERPStatus(previous)
	if !t.statusReady || t.statusClosed || t.creds.ActiveEndpoint == nil || t.candidate == nil {
		return EndpointCandidate{}, ErrEndpointUnavailable
	}
	if t.candidateDone != nil {
		return EndpointCandidate{}, ErrEndpointBusy
	}
	saved := t.creds
	if saved.ActiveEndpoint.Address == saved.Addr {
		return EndpointCandidate{}, ErrEndpointUnchanged
	}
	previousEndpoint := preparedEndpoint{Address: saved.Addr, Origin: saved.ManagedDERPOrigin}
	generation, err := reserveEndpointGeneration(&saved, previousEndpoint)
	if err != nil {
		return EndpointCandidate{}, err
	}
	candidate, err := t.rollbackCandidateLocked(ctx, generation)
	if err != nil {
		return EndpointCandidate{}, err
	}
	if err := t.saveEndpointLocked(saved); err != nil {
		_ = candidate.Listener.Close()
		return EndpointCandidate{}, err
	}
	return candidate, nil
}

func (t *Transport) rollbackCandidateLocked(ctx context.Context, generation int64) (EndpointCandidate, error) {
	if t.rollbackProbe == nil || t.rollbackProbe.closed.Load() {
		listener, err := listenEndpointPort(ctx, t.srv, endpointProbePort)
		if err != nil {
			return EndpointCandidate{}, err
		}
		t.rollbackProbe = listener
	}
	return EndpointCandidate{Address: t.creds.Addr, Generation: generation, Listener: t.rollbackProbe}, nil
}

// PairingAddress returns the currently activated pairing endpoint. The
// ordinary Hello address stays on the original path for compatible reconnects.
func (t *Transport) PairingAddress() string {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if !t.statusReady || t.statusClosed {
		return ""
	}
	active := t.creds.ActiveEndpoint
	if active == nil || active.Address == t.creds.Addr {
		return t.creds.Addr
	}
	if t.candidate == nil || t.candidate.business == nil || t.candidate.business.closed.Load() {
		return ""
	}
	return active.Address
}

// PendingEndpointGeneration identifies a stored reservation even when its
// listener cannot be reopened. Passing it to AbortEndpointCandidate preserves
// the generation check if the reservation changes before the cancellation.
func (t *Transport) PendingEndpointGeneration() (int64, bool) {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if t.statusClosed || t.creds.PreparedEndpoint == nil || t.creds.EndpointGeneration <= 0 {
		return 0, false
	}
	return t.creds.EndpointGeneration, true
}

// AbortEndpointCandidate discards only the matching reservation and shuts down
// its probe listener. Its generation remains spent.
func (t *Transport) AbortEndpointCandidate(generation int64) error {
	t.statusMu.Lock()
	if t.statusStarting || t.candidateDone != nil {
		t.statusMu.Unlock()
		return ErrEndpointBusy
	}
	if t.statusClosed || generation == 0 || generation != t.creds.EndpointGeneration {
		t.statusMu.Unlock()
		return ErrEndpointConflict
	}
	if t.creds.ActiveEndpoint != nil && generation == t.creds.ActiveEndpoint.Generation {
		t.statusMu.Unlock()
		return ErrEndpointConflict
	}
	previous := t.derpStatusLocked()
	saved := t.creds
	pending := saved.PreparedEndpoint
	saved.PreparedEndpoint = nil
	if err := t.saveEndpointLocked(saved); err != nil {
		t.statusMu.Unlock()
		return err
	}
	var err error
	if pending != nil && pending.Address == saved.Addr && t.rollbackProbe != nil {
		err = t.rollbackProbe.Close()
		t.rollbackProbe = nil
	} else if saved.RetainedEndpoint == nil && t.candidate != nil {
		err = t.candidate.close()
		t.candidate = nil
	} else if pending != nil && t.candidate != nil && pending.Address == t.candidate.Address && t.candidate.probe != nil {
		err = t.candidate.probe.Close()
	}
	t.notifyDERPStatus(previous)
	return err
}

// DialEndpointProbe enrolls the candidate dialing key and selects only the
// reverse-probe port. The caller authenticates the peer over the connection.
func (t *Transport) DialEndpointProbe(ctx context.Context, address string) (net.Conn, error) {
	return t.dialTCPPort(ctx, address, endpointProbePort)
}
