package engine

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/identity"
)

func remoteKey(t *testing.T, b byte) []byte {
	t.Helper()
	id, err := identity.FromSeed([]byte(strings.Repeat(string([]byte{b}), ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	return id.Public()
}

func expectDeviceEvent(t *testing.T, sub *Subscription, deviceID string) {
	t.Helper()
	ev, err := sub.Next(bg)
	if err != nil || ev.Kind != api.EventDevices || len(ev.Objects) != 1 || ev.Objects[0].Type != "device" || ev.Objects[0].ID != deviceID {
		t.Fatalf("event %+v %v, want device %q", ev, err, deviceID)
	}
}

func TestDeviceListShowsOneDeviceWithIndependentPaths(t *testing.T) {
	n := newNode(t, nil)
	sub, err := n.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()

	pk := remoteKey(t, 5)
	d, err := n.e.registerVerifiedDevice(pk, "Bob's phone")
	if err != nil || d.Trust != api.DeviceTrustPending || d.DisplayName() != "Bob's phone" {
		t.Fatalf("%+v %v", d, err)
	}
	// Seen again through another path: still one device.
	if again, _ := n.e.registerVerifiedDevice(pk, "Bob's phone"); again.ID != d.ID {
		t.Fatal("device duplicated")
	}
	b1, err := n.e.bindDevice(d.ID, "builtin.tailcat", []byte("peer-1"))
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := n.e.bindDevice(d.ID, "webdav.work", []byte("repo-1"))
	if ds, _ := n.e.ListDevices(bg); len(ds) != 1 || len(ds[0].Bindings) != 2 {
		t.Fatalf("%+v", ds)
	}

	// A path cannot be authorized for a device nobody trusts.
	if _, err := n.e.AuthorizeBinding(bg, api.BindingRequest{ID: b1.ID, ExpectedRevision: b1.Revision}); err == nil {
		t.Fatal("authorized a path of an untrusted device")
	}
	if _, err := n.e.ReconnectDevice(bg, d.ID, d.Revision); code(err) != api.CodeConflict {
		t.Fatal("reconnect must reject an untrusted device")
	}
	// Trust needs the fingerprint the user compared, and it is bound to this device.
	if _, err := n.e.TrustDevice(bg, api.TrustDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: "0000 0000"}); code(err) != api.CodeIdentityMismatch {
		t.Fatalf("wrong fingerprint: %v", err)
	}
	want := identity.Fingerprint(n.e.ident.Public(), pk)
	d, err = n.e.TrustDevice(bg, api.TrustDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: strings.ToLower(want)})
	if err != nil || d.Trust != api.DeviceTrustTrusted {
		t.Fatalf("%+v %v", d, err)
	}
	expectDeviceEvent(t, sub, d.ID)
	// Trusting a device grants no path.
	for _, b := range d.Bindings {
		if b.State != api.BindingPending {
			t.Fatalf("path authorized by trusting: %+v", b)
		}
	}
	a1, err := n.e.AuthorizeBinding(bg, api.BindingRequest{ID: b1.ID, ExpectedRevision: b1.Revision})
	if err != nil || a1.State != api.BindingAuthorized {
		t.Fatalf("%+v %v", a1, err)
	}
	expectDeviceEvent(t, sub, d.ID)
	if _, err := n.e.AuthorizeBinding(bg, api.BindingRequest{ID: b1.ID, ExpectedRevision: b1.Revision}); code(err) != api.CodeConflict {
		t.Fatalf("stale: %v", err)
	}
	// Pausing and removing one path leave the other untouched.
	if p, err := n.e.SetBindingSync(bg, api.SetBindingSyncRequest{ID: b1.ID, ExpectedRevision: a1.Revision, Enabled: false}); err != nil || p.SyncEnabled {
		t.Fatalf("%+v %v", p, err)
	}
	expectDeviceEvent(t, sub, d.ID)
	if err := n.e.RemoveBinding(bg, api.BindingRequest{ID: b2.ID, ExpectedRevision: b2.Revision}); err != nil {
		t.Fatal(err)
	}
	expectDeviceEvent(t, sub, d.ID)
	got, _ := n.e.GetDevice(bg, d.ID)
	if len(got.Bindings) != 1 || got.Bindings[0].ID != b1.ID || got.Bindings[0].State != api.BindingAuthorized {
		t.Fatalf("%+v", got.Bindings)
	}

	// Renaming is the user's; the device's own name never overwrites it.
	named, err := n.e.RenameDevice(bg, api.RenameDeviceRequest{ID: d.ID, ExpectedRevision: got.Revision, Name: "Bob"})
	if err != nil || named.DisplayName() != "Bob" {
		t.Fatalf("%+v %v", named, err)
	}
	expectDeviceEvent(t, sub, d.ID)
	if _, err := n.e.registerVerifiedDevice(pk, "Evil name"); err != nil {
		t.Fatal(err)
	}
	if g, _ := n.e.GetDevice(bg, d.ID); g.DisplayName() != "Bob" || g.Trust != api.DeviceTrustTrusted {
		t.Fatalf("%+v", g)
	}
	if _, err := n.e.RenameDevice(bg, api.RenameDeviceRequest{ID: d.ID, ExpectedRevision: named.Revision, Name: "bad\nname"}); code(err) != api.CodeInvalidArgument {
		t.Fatal(err)
	}

	// Unpair removes every path and the device from the list.
	cur, _ := n.e.GetDevice(bg, d.ID)
	if err := n.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	expectDeviceEvent(t, sub, d.ID)
	if ds, _ := n.e.ListDevices(bg); len(ds) != 0 {
		t.Fatalf("%+v", ds)
	}
	if _, err := n.e.GetDevice(bg, d.ID); code(err) != api.CodeNotFound {
		t.Fatal(err)
	}
	// Rediscovery needs a new approval.
	if r, _ := n.e.registerVerifiedDevice(pk, "Bob's phone"); r.Trust != api.DeviceTrustPending || len(r.Bindings) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestDeviceIdentityConflictIsRefused(t *testing.T) {
	n := newNode(t, nil)
	d, _ := n.e.registerVerifiedDevice(remoteKey(t, 6), "x")
	// The same key can never register under another id (ids derive from keys),
	// and a different key gets its own id: no record is ever overwritten.
	o, _ := n.e.registerVerifiedDevice(remoteKey(t, 7), "x")
	if o.ID == d.ID {
		t.Fatal("two keys, one device")
	}
	if ds, _ := n.e.ListDevices(bg); len(ds) != 2 {
		t.Fatalf("%+v", ds)
	}
}

// registerVerifiedDevice and bindDevice seed the store the way a verified
// handshake would, without synthesizing device events on behalf of production code.
func (e *Engine) registerVerifiedDevice(publicKey []byte, reportedName string) (api.Device, error) {
	d, err := e.st.AddDevice(identity.DeviceID(publicKey), publicKey, reportedName)
	if err != nil {
		return api.Device{}, publicError(devices.StoreError(err))
	}
	loaded, err := e.dev.GetDevice(d.ID)
	return loaded, publicError(err)
}

func (e *Engine) bindDevice(deviceID, instanceID string, remoteContext []byte) (api.DeviceBinding, error) {
	b, err := e.st.AddBinding(ids.Hex(16), deviceID, instanceID, remoteContext)
	if err != nil {
		return api.DeviceBinding{}, publicError(devices.StoreError(err))
	}
	return e.dev.ProjectBinding(b), nil
}

func TestApproveDeviceIsAtomicAndBindsTheReviewedPaths(t *testing.T) {
	n := newNode(t, nil)
	d, _ := n.e.registerVerifiedDevice(remoteKey(t, 31), "phone")
	b1, _ := n.e.bindDevice(d.ID, "one", []byte("context-one"))
	b2, _ := n.e.bindDevice(d.ID, "two", []byte("context-two"))
	req := api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: d.Fingerprint,
		Bindings: []api.BindingRequest{{ID: b1.ID, ExpectedRevision: b1.Revision}, {ID: b2.ID, ExpectedRevision: b2.Revision}}}
	// A later context change must roll back the entire approval, including the
	// device trust and the earlier path in the request.
	if _, err := n.e.bindDevice(d.ID, "two", []byte("new-context")); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.ApproveDevice(bg, req); code(err) != api.CodeConflict {
		t.Fatalf("stale context: %v", err)
	}
	got, _ := n.e.GetDevice(bg, d.ID)
	if got.Trust != api.DeviceTrustPending {
		t.Fatalf("partial trust: %+v", got)
	}
	for _, b := range got.Bindings {
		if b.State != api.BindingPending {
			t.Fatalf("partial authorization: %+v", b)
		}
	}
	req.Bindings = nil
	for _, b := range got.Bindings {
		req.Bindings = append(req.Bindings, api.BindingRequest{ID: b.ID, ExpectedRevision: b.Revision})
	}
	stale := req
	stale.Bindings = append([]api.BindingRequest(nil), req.Bindings[:1]...)
	if _, err := n.e.ApproveDevice(bg, stale); code(err) != api.CodeConflict {
		t.Fatalf("missing path: %v", err)
	}
	if _, err := n.e.RenameDevice(bg, api.RenameDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, Name: "renamed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.ApproveDevice(bg, req); code(err) != api.CodeConflict {
		t.Fatalf("stale device: %v", err)
	}
	got, _ = n.e.GetDevice(bg, d.ID)
	req.ExpectedRevision = got.Revision
	approved, err := n.e.ApproveDevice(bg, req)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Trust != api.DeviceTrustTrusted {
		t.Fatalf("not trusted: %+v", approved)
	}
	for _, b := range approved.Bindings {
		if b.State != api.BindingAuthorized {
			t.Fatalf("not authorized: %+v", b)
		}
	}
	// Already trusted devices need the user's fingerprint for each new path too.
	b3, err := n.e.bindDevice(d.ID, "three", []byte("context-three"))
	if err != nil {
		t.Fatal(err)
	}
	req.ExpectedRevision = approved.Revision
	req.Bindings = []api.BindingRequest{{ID: b3.ID, ExpectedRevision: b3.Revision}}
	req.ExpectedFingerprint = "wrong"
	if _, err := n.e.ApproveDevice(bg, req); code(err) != api.CodeIdentityMismatch {
		t.Fatalf("trusted fingerprint bypass: %v", err)
	}
	req.ExpectedFingerprint = ""
	if _, err := n.e.ApproveDevice(bg, req); code(err) != api.CodeInvalidArgument {
		t.Fatalf("missing fingerprint: %v", err)
	}
}
