import type { EngineDevice, NearbyPairingPeer } from "./types";

export const DEMO_NEARBY_LABEL = "9263";

export const DEMO_NEARBY_PEERS: readonly NearbyPairingPeer[] = [
  { handle: 'demo-nearby-1', instance: '0123456789abcdef0123456789abcdef', label: '4821' },
  { handle: 'demo-nearby-2', instance: 'fedcba9876543210fedcba9876543210', label: '7352' },
];

const DEMO_VERIFY_DEVICE: EngineDevice = {
  id: 'demo-macbook-pro',
  name: 'Mark 的 MacBook Pro',
  reported_name: 'Mark 的 MacBook Pro',
  trust: 'pending',
  fingerprint: 'A72C 09BF 83D1 E564 72A8 F9C0 16BE 4D35',
  revision: 1,
  lan_request_id: 'demo-lan-req-1',
  updated_ms: 0,
  device_info: { kind: 'computer', os: 'macos' },
  bindings: [
    {
      id: 'demo-cross-binding-1',
      instance_id: 'builtin.tailcat',
      state: 'pending',
      sync_enabled: true,
      revision: 1,
      connection: 'connecting',
    },
    {
      id: 'demo-lan-binding-1',
      instance_id: 'engine:lan',
      state: 'pending',
      sync_enabled: true,
      revision: 1,
      connection: 'connecting',
    },
  ],
};

export function demoNearbyDevice(handle: string | undefined, id: string, window: string): EngineDevice {
  const device: EngineDevice = JSON.parse(JSON.stringify(DEMO_VERIFY_DEVICE));
  device.id = id;
  device.lan_request_id = window;
  if (handle === "demo-nearby-2") device.name = device.reported_name = "Mark 的 iPad";
  return device;
}
