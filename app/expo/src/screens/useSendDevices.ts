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
  const allowLanDirect = useEngineStore(({ snapshot }) => {
    const sync = snapshot?.settings.value.sync;
    const policy = sync?.transport_policy;
    return policy?.enabled ? policy.lan_direct : Boolean(sync?.lan_direct?.enabled);
  });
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

  const { availableIds, broadcastIds, broadcastTitle, broadcastHint } = useMemo(() => {
    const availableIds: string[] = [];
    const attempts: string[] | undefined = allowLanDirect && !allowCloud ? [] : undefined;
    let hasRelayTarget = false;
    for (const device of trustedDevices) {
      const route = estimatedSendRoute(device, allowCloud);
      if (route) availableIds.push(device.id);
      if (route === "relay") hasRelayTarget = true;
      // Preserve the previous broadcast scope for Engine LAN admission.
      // A ready relay binding says nothing about LAN reachability.
      if (attempts && (route || hasRelayRoute(device))) attempts.push(device.id);
    }
    const broadcastIds = attempts ?? availableIds;
    if (broadcastIds.length > availableIds.length) {
      return {
        availableIds,
        broadcastIds,
        broadcastTitle: "share:send.attemptTitle",
        broadcastHint: "share:send.knownAvailableHint",
      } as const;
    }
    const broadcastHint =
      availableIds.length === 0
        ? "share:send.noAvailableHint"
        : hasRelayTarget
          ? "share:send.allAvailableHint"
          : "share:send.connectedOnlyHint";
    return {
      availableIds,
      broadcastIds,
      broadcastTitle: "share:send.allAvailableTitle",
      broadcastHint,
    } as const;
  }, [trustedDevices, allowCloud, allowLanDirect]);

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
    availableIds,
    broadcastIds,
    broadcastTitle,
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
