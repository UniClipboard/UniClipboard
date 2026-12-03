import { useCallback, useEffect, useMemo, useState } from "react";
import { useEngineStore } from "@/engine/store";
import type { EngineDevice } from "@/engine/types";

export function isDeviceConnected(device: EngineDevice): boolean {
  return Boolean(device.bindings?.some((b) => b.connection === "connected"));
}

export function isDeviceRelayReady(device: EngineDevice): boolean {
  return Boolean(device.bindings?.some((b) => b.relay_route_ready));
}

export function isDeviceAvailable(device: EngineDevice): boolean {
  return isDeviceConnected(device) || isDeviceRelayReady(device);
}

function deviceAvailabilityRank(device: EngineDevice): number {
  if (isDeviceConnected(device)) return 0;
  if (isDeviceRelayReady(device)) return 1;
  return 2;
}

export function useSendDevices(visible: boolean) {
  const devices = useEngineStore((state) => state.devices);
  const [selection, setSelection] = useState<string[]>([]);
  const [multiSelect, setMultiSelect] = useState(false);

  const trustedDevices = useMemo(
    () =>
      devices
        .filter((device) => device.trust === "trusted")
        .sort((a, b) => deviceAvailabilityRank(a) - deviceAvailabilityRank(b)),
    [devices],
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
