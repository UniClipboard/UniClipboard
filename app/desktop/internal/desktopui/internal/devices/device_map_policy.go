package devices

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type deviceMapPolicyState struct {
	batch *mapPolicyBatch
	// The previous selection belongs to one path and one direction. Never
	// re-enable a type on a different path just because it has the same peer.
	saved map[mapPolicyKey]mapKinds
}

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

// Compile only explicitly edited cells. The other direction, locked types
// and mixed batch values must retain their individual per-path settings.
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
	if d.mapPolicy.saved == nil {
		d.mapPolicy.saved = make(map[mapPolicyKey]mapKinds)
	}
	d.mapPolicy.saved[key] = current & allowed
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
	d.setLiveBindingPolicy(b.id, b.revision, nil, next)
	d.host.Publish()
}

func (d *Page) toggleMapDirection(key mapPolicyKey, b deviceBinding, restore bool) {
	allowed := d.mapEditableKinds(b)
	edit := mapPolicyEdit{changed: allowed}
	if restore {
		edit.enabled = d.mapPolicy.saved[key] & allowed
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
	// The arrow represents the entire direction for one peer. Use a local
	// selection so dragging never picks up the batch sheet's other devices.
	batch := mapPolicyBatch{selected: make(map[string]string, len(v.bindings))}
	for _, b := range v.bindings {
		if b.state == "authorized" {
			batch.selected[b.id] = id
		}
	}
	edit := mapPolicyEdit{changed: mapText | mapImages | mapFiles}
	if send {
		batch.send = edit
	} else {
		batch.receive = edit
	}
	_, changes := d.mapBatchChanges(&batch, true)
	if len(changes) == 0 {
		return
	}
	d.deviceMap.showGear(mapGearTarget{})
	d.setLiveBindingChanges(changes, "同步策略已保存")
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
		if !on && d.mapPolicy.saved[key]&allowed != 0 {
			d.toggleMapDirection(key, b, true)
			return
		}
	}
	d.deviceMap.showGear(target)
}

type mapPolicyBatch struct {
	// Membership is explicit and scoped to the peer that owned the path
	// when it was selected. Newly discovered paths never join an open edit.
	selected      map[string]string
	send, receive mapPolicyEdit
}

func (d *Page) openMapBatch() {
	batch := &mapPolicyBatch{selected: make(map[string]string)}
	for _, v := range d.devices {
		if v.id == "local" {
			continue
		}
		paths := authorizedBindings(v)
		if len(paths) == 1 && d.mapEditableKinds(paths[0]) != 0 {
			batch.selected[paths[0].id] = v.id
		}
	}
	d.mapPolicy.batch = batch
	d.host.Publish()
}

type mapBatchSummary struct {
	allowed, anySend, anyReceive, missingSend, missingReceive mapKinds
}

func (s mapBatchSummary) changed(batch *mapPolicyBatch) bool {
	changed := func(edit mapPolicyEdit, anyOn, anyOff mapKinds) bool {
		turnOn, turnOff := edit.changed&edit.enabled, edit.changed&^edit.enabled
		return turnOn&anyOff != 0 || turnOff&anyOn != 0
	}
	return changed(batch.send, s.anySend, s.missingSend) || changed(batch.receive, s.anyReceive, s.missingReceive)
}

// Re-evaluate capabilities and per-binding revisions when applying the draft.
func (d *Page) mapBatchChanges(batch *mapPolicyBatch, apply bool) (mapBatchSummary, []devices.PolicyEdit) {
	var summary mapBatchSummary
	var changes []devices.PolicyEdit
	for _, v := range d.devices {
		if v.id == "local" || v.id == "" {
			continue
		}
		for _, b := range v.bindings {
			if batch.selected[b.id] != v.id {
				continue
			}
			allowed := d.mapEditableKinds(b)
			if allowed == 0 {
				continue
			}
			out, in := mapDirectionKinds(b.policy, true), mapDirectionKinds(b.policy, false)
			summary.allowed |= allowed
			summary.anySend |= out & allowed
			summary.anyReceive |= in & allowed
			summary.missingSend |= allowed &^ out
			summary.missingReceive |= allowed &^ in
			if !apply {
				continue
			}
			next := batch.send.apply(b.policy, true, allowed)
			next = batch.receive.apply(next, false, allowed)
			if next == b.policy.Normalized() {
				continue
			}
			d.rememberMapDirection(mapPolicyKey{v.id, b.id, true}, out, mapDirectionKinds(next, true), allowed)
			d.rememberMapDirection(mapPolicyKey{v.id, b.id, false}, in, mapDirectionKinds(next, false), allowed)
			changes = append(changes, devices.PolicyEdit{PeerID: v.id, ID: b.id, Revision: b.revision, Policy: next})
		}
	}
	return summary, changes
}
