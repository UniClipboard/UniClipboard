import { test } from 'node:test';
import assert from 'node:assert/strict';
import { shouldOpenApproval, lanRestoreAction, approvalPrimaryAction, needsDeviceApproval } from '../src/screens/pairing/pairingUtils.ts';

test('LAN restore requires existing Tailcat trust and preserves the retained path', () => {
  const source = { instance_id: 'builtin.tailcat', state: 'authorized', sync_enabled: true };
  const lan = { ...source, instance_id: 'engine:lan' };
  const peer = { trust: 'trusted', bindings: [source] };
  assert.equal(lanRestoreAction(peer), undefined);
  assert.equal(lanRestoreAction({ ...peer, lan_rearm_id: 'local' }), 'rearm');
  const waiting = { ...peer, lan_request_id: 'waiting:id', lan_request_restore: true };
  assert.ok(needsDeviceApproval(waiting));
  assert.equal(shouldOpenApproval(waiting), false);
  const active = { ...waiting, lan_request_expires_ms: Date.now() + 120000 };
  assert.equal(shouldOpenApproval(active), false);
  assert.equal(approvalPrimaryAction(active).scope, 'lan');
  assert.equal(shouldOpenApproval({ ...peer, trust: 'pending' }), true);
  assert.equal(approvalPrimaryAction(waiting), null);
  assert.equal(lanRestoreAction({ ...peer, trust: 'pending' }), undefined);
  assert.equal(lanRestoreAction({ ...peer, bindings: [{ ...source, sync_enabled: false }] }), undefined);
  const kept = { ...peer, bindings: [source, lan] };
  assert.equal(lanRestoreAction(kept), undefined);
  assert.equal(lanRestoreAction({ ...kept, lan_rearm_id: 'blocked' }), 'rearm');
  const live = { ...kept, lan_request_id: 'live', lan_request_automatic: true };
  assert.equal(lanRestoreAction(live), undefined);
  assert.ok(needsDeviceApproval(live));
  assert.equal(approvalPrimaryAction(live).scope, 'lan');
});
