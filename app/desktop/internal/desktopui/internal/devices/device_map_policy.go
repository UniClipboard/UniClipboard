package devices

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type mapPolicyKey struct {
	deviceID, bindingID string
	send                bool
}

type mapKinds uint8

const (
	mapText mapKinds = 1 << iota
	mapImages
	mapFiles
)

var mapPolicyKinds = [...]struct {
	bit  mapKinds
	kind string
}{
	{mapText, "text"}, {mapImages, "images"}, {mapFiles, "files"},
}

func mapDirectionKinds(p engineapi.BindingSyncPolicy, send bool) mapKinds {
	p = p.Normalized()
	var kinds mapKinds
	for i, dir := range [...]engineapi.SyncDirection{p.Text, p.Images, p.Files} {
		if (send && dir.AllowsSend()) || (!send && dir.AllowsReceive()) {
			kinds |= mapPolicyKinds[i].bit
		}
	}
	return kinds
}

func (d *Page) mapEditableKinds(b deviceBinding) mapKinds {
	if !b.syncEnabled || b.state != "authorized" || !d.globalSyncEnabled() {
		return 0
	}
	ch := d.actions.Pairing.Channel(b.instanceID)
	var kinds mapKinds
	for _, item := range mapPolicyKinds {
		if _, restriction := d.bindingTypeLockedReason(ch, item.kind); restriction == devices.Unrestricted {
			kinds |= item.bit
		}
	}
	return kinds
}

func (d *Page) mapDirection(v device, send bool) (on, editable bool) {
	if v.id == "local" || v.id == "" {
		return false, false
	}
	for _, b := range v.bindings {
		allowed := d.mapEditableKinds(b)
		editable = editable || allowed != 0
		if allowed != 0 && mapDirectionKinds(b.policy, send)&allowed != 0 {
			return true, true
		}
	}
	return false, editable
}

// Keep the opposite direction and locked content types unchanged.
type mapPolicyEdit struct {
	changed, enabled mapKinds
}

func (edit mapPolicyEdit) apply(p engineapi.BindingSyncPolicy, send bool, allowed mapKinds) engineapi.BindingSyncPolicy {
	p = p.Normalized()
	for i, dir := range [...]*engineapi.SyncDirection{&p.Text, &p.Images, &p.Files} {
		bit := mapPolicyKinds[i].bit
		if edit.changed&allowed&bit == 0 {
			continue
		}
		out, in := dir.AllowsSend(), dir.AllowsReceive()
		if send {
			out = edit.enabled&bit != 0
		} else {
			in = edit.enabled&bit != 0
		}
		switch {
		case out && in:
			*dir = engineapi.SyncDirectionBidirectional
		case out:
			*dir = engineapi.SyncDirectionSendOnly
		case in:
			*dir = engineapi.SyncDirectionReceiveOnly
		default:
			*dir = engineapi.SyncDirectionDisabled
		}
	}
	return p
}

func (d *Page) rememberMapDirection(key mapPolicyKey, current, next, allowed mapKinds) {
	if current&allowed == 0 || next&allowed != 0 {
		return
	}
	if d.deviceMap.savedDirections == nil {
		d.deviceMap.savedDirections = make(map[mapPolicyKey]mapKinds)
	}
	d.deviceMap.savedDirections[key] = current & allowed
}

func (d *Page) editMapDirection(key mapPolicyKey, rev int64, edit mapPolicyEdit) {
	if d.host.Busy() || key.deviceID == "local" {
		return
	}
	v, b := d.findDeviceBinding(key.bindingID)
	if b == nil || v.id != key.deviceID || b.revision != rev {
		return
	}
	allowed := d.mapEditableKinds(*b)
	if edit.changed&allowed == 0 {
		return
	}
	next := edit.apply(b.policy, key.send, allowed)
	if next == b.policy.Normalized() {
		return
	}
	d.rememberMapDirection(key, mapDirectionKinds(b.policy, key.send), mapDirectionKinds(next, key.send), allowed)
	d.setLiveBindingPolicy(b.id, b.revision, next)
	d.host.Publish()
}

func (d *Page) toggleMapDirection(key mapPolicyKey, b deviceBinding, restore bool) {
	allowed := d.mapEditableKinds(b)
	edit := mapPolicyEdit{changed: allowed}
	if restore {
		edit.enabled = d.deviceMap.savedDirections[key] & allowed
		if edit.enabled == 0 {
			return
		}
	}
	d.editMapDirection(key, b.revision, edit)
}

func (d *Page) stopMapDirection(id string, send bool) {
	v := d.deviceByID(id)
	if v == nil || id == "" || id == "local" || d.host.Busy() {
		return
	}
	// A dropped arrow stops one direction on this peer's editable paths.
	var changes []devices.PolicyEdit
	for _, b := range v.bindings {
		allowed := d.mapEditableKinds(b)
		active := mapDirectionKinds(b.policy, send) & allowed
		if active == 0 {
			continue
		}
		d.rememberMapDirection(mapPolicyKey{id, b.id, send}, active, 0, allowed)
		next := mapPolicyEdit{changed: allowed}.apply(b.policy, send, allowed)
		changes = append(changes, devices.PolicyEdit{PeerID: id, ID: b.id, Revision: b.revision, Policy: next})
	}
	if len(changes) == 0 {
		return
	}
	d.deviceMap.showGear(mapGearTarget{})
	d.setLivePeerPolicies(id, changes)
	d.host.Publish()
}

func (d *Page) openMapDirection(id string, send bool) {
	target := mapGearTarget{id: id, send: send}
	if d.deviceMap.activeGear() == target {
		d.deviceMap.popup.Set(mapGearTarget{})
		return
	}
	v := d.deviceByID(id)
	if v == nil || id == "local" || id == "" {
		return
	}
	paths := authorizedBindings(*v)
	if len(paths) == 0 {
		return
	}
	// Restoring a multi-path connection still requires an explicit choice.
	if len(paths) == 1 {
		b := paths[0]
		allowed := d.mapEditableKinds(b)
		on := mapDirectionKinds(b.policy, send)&allowed != 0
		key := mapPolicyKey{id, b.id, send}
		// A disabled policy contains no information about which types the
		// user previously allowed. Only restore a known, still-allowed mask.
		if !on && d.deviceMap.savedDirections[key]&allowed != 0 {
			d.toggleMapDirection(key, b, true)
			return
		}
	}
	d.deviceMap.showGear(target)
}
