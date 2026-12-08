import { useCallback, useEffect, useMemo, useState } from "react";
import { useEngineStore } from "@/engine/store";
import type { EngineDevice } from "@/engine/types";
import { getSendDeviceUsage } from "./sendDeviceUsage";

export function isDeviceConnected(device: EngineDevice): boolean {
  return Boolean(device.bindings?.some((b) => b.connection === "connected"));
}

export function isDeviceConnectedViaDerp(device: EngineDevice): boolean {
  const connected = device.bindings?.filter((b) => b.connection === "connected") ?? [];
  return connected.length > 0 && connected.every((b) => b.connection_path === "derp");
}

export function isDeviceRelayReady(device: EngineDevice): boolean {
  return Boolean(device.bindings?.some((b) => b.relay_route_ready));
}

export function isDeviceAvailable(device: EngineDevice): boolean {
  return isDeviceConnected(device) || isDeviceRelayReady(device);
}

export function useSendDevices(visible: boolean) {
  const devices = useEngineStore((state) => state.devices);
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

  const availableDevices = useMemo(
    () => trustedDevices.filter(isDeviceAvailable),
    [trustedDevices],
  );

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
    selectedDeviceIds,
    multiSelect,
    toggleDeviceSelection,
    enterMultiSelect,
    exitMultiSelect,
    toggleMultiSelect,
  };
}
