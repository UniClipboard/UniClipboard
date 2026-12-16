import { useCallback, useEffect, useMemo, useState } from "react";
import { useEngineStore } from "@/engine/store";
import type { EngineDevice, EngineStateSnapshot } from "@/engine/types";
import { getSendDeviceUsage } from "./sendDeviceUsage";

export function outboundCloud(snapshot: EngineStateSnapshot | null): boolean {
  const sync = snapshot?.settings.value.sync;
  const policy = sync?.transport_policy;
  return Boolean(sync?.relay?.enabled && (!policy?.enabled || policy.cloud));
}

function isDeviceConnected(device: EngineDevice) {
  return device.bindings?.some((binding) => binding.connection === "connected");
}

function hasRelayRoute(device: EngineDevice) {
  return device.bindings?.some((binding) => binding.relay_route_ready);
}

export function estimatedSendRoute(device: EngineDevice, allowCloud: boolean) {
  if (isDeviceConnected(device)) return "p2p";
  if (allowCloud && hasRelayRoute(device)) return "relay";
  return "";
}

// Keep the existing progress slots until the Engine reports actual targets.
// An accepted operation can use LAN Direct even with no Tailcat connection.
export function operationDeviceIds(devices: EngineDevice[]) {
  return devices
    .filter(
      (device) => device.trust === "trusted" && (isDeviceConnected(device) || hasRelayRoute(device)),
    )
    .map((device) => device.id);
}

export function useSendDevices(visible: boolean) {
  const devices = useEngineStore((state) => state.devices);
  const allowCloud = useEngineStore((state) => outboundCloud(state.snapshot));
  const [selection, setSelection] = useState<string[]>([]);
  const [multiSelect, setMultiSelect] = useState(false);
  const [ranking, setRanking] = useState(() => ({ visible, counts: getSendDeviceUsage() }));

  // Freeze the usage counts for this opening while the device details stay live.
  if (ranking.visible !== visible) {
    setRanking({ visible, counts: visible ? getSendDeviceUsage() : ranking.counts });
  }

  const trustedDevices = useMemo(
    () =>
      devices
        .filter((device) => device.trust === "trusted")
        .sort((a, b) => (ranking.counts.get(b.id) ?? 0) - (ranking.counts.get(a.id) ?? 0)),
    [devices, ranking.counts],
  );

  const { availableDevices, broadcastHint } = useMemo(() => {
    let hasRelayTarget = false;
    const availableDevices = trustedDevices.filter((device) => {
      const route = estimatedSendRoute(device, allowCloud);
      if (route === "relay") hasRelayTarget = true;
      return Boolean(route);
    });
    const broadcastHint =
      availableDevices.length === 0
        ? "share:send.noAvailableHint"
        : hasRelayTarget
          ? "share:send.allAvailableHint"
          : "share:send.connectedOnlyHint";
    return { availableDevices, broadcastHint } as const;
  }, [trustedDevices, allowCloud]);

  const selectedDeviceIds = useMemo(
    () => selection.filter((id) => trustedDevices.some((device) => device.id === id)),
    [selection, trustedDevices],
  );

  useEffect(() => {
    if (!visible) {
      setSelection([]);
      setMultiSelect(false);
    }
  }, [visible]);

  const toggleDeviceSelection = useCallback((id: string) => {
    setSelection((current) =>
      current.includes(id)
        ? current.filter((selected) => selected !== id)
        : [...current, id],
    );
  }, []);

  const enterMultiSelect = useCallback((initialDeviceId?: string) => {
    setMultiSelect(true);
    if (initialDeviceId) {
      setSelection((current) =>
        current.includes(initialDeviceId) ? current : [...current, initialDeviceId],
      );
    }
  }, []);

  const exitMultiSelect = useCallback(() => {
    setMultiSelect(false);
    setSelection([]);
  }, []);

  const toggleMultiSelect = useCallback(() => {
    setMultiSelect((prev) => {
      if (prev) setSelection([]);
      return !prev;
    });
  }, []);

  return {
    trustedDevices,
    availableDevices,
    allowCloud,
    broadcastHint,
    selectedDeviceIds,
    multiSelect,
    toggleDeviceSelection,
    enterMultiSelect,
    exitMultiSelect,
    toggleMultiSelect,
  };
}
