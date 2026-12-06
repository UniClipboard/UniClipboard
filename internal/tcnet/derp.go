package tcnet

import (
	"context"
	"errors"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/internal/managedderp"
)

// DERPStatus contains only safe categories for the current transport.
type DERPStatus struct {
	EffectiveMode   string `json:"effective_mode"`
	EnrollmentState string `json:"enrollment_state"`
	MigrationState  string `json:"migration_state"`
	ErrorCode       string `json:"error_code,omitempty"`
}

// RetainsManagedEndpoint reports whether ordinary configuration must preserve
// the authority of a staged or published endpoint.
func (s DERPStatus) RetainsManagedEndpoint() bool {
	switch s.MigrationState {
	case "prepared", "committed":
		return true
	case "rolled_back":
		return false
	default:
		return s.EffectiveMode == "managed"
	}
}

type derpStartup struct {
	region   *tailcfg.DERPRegion
	client   *managedderp.Client
	origin   string
	maintain bool
	status   DERPStatus
}

func (t *Transport) initialDERPStatus(savedManaged bool) DERPStatus {
	status := DERPStatus{EffectiveMode: "public", EnrollmentState: "disabled", MigrationState: "none"}
	switch {
	case savedManaged:
		status.EffectiveMode = "managed"
		status.MigrationState = "required"
	case t.opts.DERPMapURL != "":
		status.EffectiveMode = "manual"
	}
	if t.opts.DiscoverManagedDERP != nil {
		status.EnrollmentState = "pending"
	}
	return status
}

func (t *Transport) prepareDERP(pinned *tailcfg.DERPRegion) (derpStartup, error) {
	origin := t.creds.ManagedDERPOrigin
	plan := derpStartup{region: pinned, origin: origin, status: t.initialDERPStatus(origin != "")}
	if pinned == nil && (origin != "" || t.creds.Addr != "" && t.opts.DiscoverManagedDERP != nil) {
		plan.status.EffectiveMode = "unavailable"
		plan.status.EnrollmentState = "failed"
		plan.status.ErrorCode = "bad_credentials"
		return plan, ErrBadCredentials
	}
	if t.opts.DiscoverManagedDERP != nil {
		if err := t.prepareManagedDERP(&plan); err != nil {
			return plan, err
		}
	}
	if plan.region == nil {
		region, err := t.selectDefaultRegion()
		if err != nil {
			plan.status.EffectiveMode = "unavailable"
			plan.status.ErrorCode = "derp_map_unavailable"
			return plan, err
		}
		plan.region = region
	}
	return plan, nil
}

func (t *Transport) prepareManagedDERP(plan *derpStartup) error {
	managed, err := t.opts.DiscoverManagedDERP(t.startCtx)
	if err != nil {
		return plan.enrollmentFailed(err)
	}
	if managed == nil {
		plan.status.EnrollmentState = "unsupported"
		return nil
	}
	plan.client = managed
	if plan.region != nil && !managed.MatchesRegion(plan.region) {
		plan.status.MigrationState = "required"
		return nil
	}
	if plan.origin != "" && plan.origin != managed.Origin() {
		// A captured address pins a network route, and the stored origin pins
		// its registration authority. A different authority needs a switch.
		plan.client = nil
		return nil
	}
	plan.status.MigrationState = "none"
	if err := managed.Enroll(t.startCtx, t.srv.Key.Public(), managedderp.RoleListener); err != nil {
		plan.maintain = plan.origin != ""
		return plan.enrollmentFailed(err)
	}
	plan.maintain = true
	plan.status.EnrollmentState = "registered"
	if plan.region == nil {
		plan.region = managed.Region()
	}
	plan.origin = managed.Origin()
	plan.status.EffectiveMode = "managed"
	return nil
}

func (plan *derpStartup) enrollmentFailed(err error) error {
	plan.status.EnrollmentState = "failed"
	plan.status.ErrorCode = managedderp.Code(err)
	if plan.region != nil {
		return nil
	}
	plan.status.EffectiveMode = "unavailable"
	return errors.New("start tailcat: managed DERP preparation failed")
}

func (t *Transport) selectDefaultRegion() (*tailcfg.DERPRegion, error) {
	ci := &tailcat.ConnInfo{RegionID: -1}
	opts := []any{tailcat.ExpandForServer}
	if t.opts.DERPMapURL != "" {
		opts = append(opts, tailcat.DERPMapURL(t.opts.DERPMapURL))
	}
	if err := ci.Expand(t.startCtx, opts...); err != nil || len(ci.Region) == 0 {
		return nil, errors.New("start tailcat: DERP map unavailable")
	}
	return ci.Region[0], nil
}

// DERPStatus returns the last safe setup status and any dialer failure.
func (t *Transport) DERPStatus() DERPStatus {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	return t.derpStatusLocked()
}

func (t *Transport) derpStatusLocked() DERPStatus {
	status := t.derpStatus
	if t.creds.ActiveEndpoint != nil {
		status.MigrationState = "rolled_back"
		if t.creds.ActiveEndpoint.Address != t.creds.Addr {
			status.MigrationState = "committed"
		}
		if status.MigrationState == "committed" && t.candidate != nil && t.candidate.business != nil && !t.candidate.business.closed.Load() {
			status.EffectiveMode = "managed"
			status.EnrollmentState = "registered"
			status.ErrorCode = ""
		}
	}
	if t.creds.PreparedEndpoint != nil {
		status.MigrationState = "prepared"
	}
	if t.candidate != nil && t.candidate.enrollmentError != "" {
		status.EnrollmentState = "failed"
		status.ErrorCode = t.candidate.enrollmentError
	}
	if status.ErrorCode == "" && t.dialError != "" {
		status.ErrorCode = t.dialError
		status.EnrollmentState = "failed"
	}
	return status
}

// notifyDERPStatus releases statusMu before calling any host code.
func (t *Transport) notifyDERPStatus(previous DERPStatus) {
	changed := previous != t.derpStatusLocked()
	t.statusMu.Unlock()
	if changed && t.opts.DERPStatusChanged != nil {
		t.opts.DERPStatusChanged()
	}
}

func (t *Transport) reportListenerEnrollment(err error) {
	t.statusMu.Lock()
	if t.statusClosed || t.startCtx.Err() != nil {
		t.statusMu.Unlock()
		return
	}
	previous := t.derpStatusLocked()
	t.derpStatus.EnrollmentState = "registered"
	t.derpStatus.ErrorCode = managedderp.Code(err)
	if err != nil {
		t.derpStatus.EnrollmentState = "failed"
	}
	t.notifyDERPStatus(previous)
}

func (t *Transport) managedForDial(ci tailcat.ConnInfo) (*managedderp.Client, error) {
	t.statusMu.Lock()
	defer t.statusMu.Unlock()
	if t.statusClosed || t.opts.DiscoverManagedDERP != nil && !t.statusReady {
		return nil, errors.New("dial tailcat: transport unavailable")
	}
	if t.managed == nil || len(ci.Region) != 1 || !t.managed.MatchesRegion(ci.Region[0]) {
		return nil, nil
	}
	return t.managed, nil
}

func (t *Transport) enrollDialer(ctx context.Context, managed *managedderp.Client, client *peerClient) error {
	t.mu.Lock()
	enrolled := client.stopMaintenance != nil
	t.mu.Unlock()
	if enrolled {
		return nil
	}

	node := client.client.Key.Public()
	err := managed.Enroll(ctx, node, managedderp.RoleDialer)
	if err != nil {
		if ctx.Err() == nil {
			t.reportDialerEnrollment(node, err)
		}
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if client.stopMaintenance == nil {
		maintainCtx, stop := context.WithCancel(t.startCtx)
		client.stopMaintenance = stop
		go managed.Maintain(maintainCtx, node, managedderp.RoleDialer, func(err error) {
			if maintainCtx.Err() == nil {
				t.reportDialerEnrollment(node, err)
			}
		})
	}
	return nil
}

func (t *Transport) reportDialerEnrollment(node key.NodePublic, err error) {
	t.statusMu.Lock()
	if t.statusClosed || t.startCtx.Err() != nil {
		t.statusMu.Unlock()
		return
	}
	previous := t.derpStatusLocked()
	if err != nil {
		t.dialErrorKey = node
		t.dialError = managedderp.Code(err)
	} else if t.dialErrorKey == node {
		t.dialErrorKey = key.NodePublic{}
		t.dialError = ""
	}
	t.notifyDERPStatus(previous)
}
