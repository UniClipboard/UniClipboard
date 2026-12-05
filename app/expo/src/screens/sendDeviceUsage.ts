import AsyncStorage from "@react-native-async-storage/async-storage";

const STORAGE_KEY = "unic.send-device-usage";

let counts = new Map<string, number>();
let load: Promise<void> | undefined;
let save = Promise.resolve();

export function loadSendDeviceUsage(): Promise<void> {
  load ??= AsyncStorage.getItem(STORAGE_KEY)
    .then((stored) => {
      if (!stored) return;
      const parsed: unknown = JSON.parse(stored);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return;
      const next = new Map<string, number>();
      for (const [id, count] of Object.entries(parsed)) {
        if (typeof count === "number" && Number.isSafeInteger(count) && count > 0) {
          next.set(id, count);
        }
      }
      counts = next;
    })
    .catch(() => {});
  return load;
}

export function getSendDeviceUsage(): ReadonlyMap<string, number> {
  return counts;
}

export function recordSendDeviceUsage(deviceIds: readonly string[]): void {
  if (deviceIds.length === 0) return;
  const next = new Map(counts);
  for (const id of new Set(deviceIds)) {
    next.set(id, (next.get(id) ?? 0) + 1);
  }
  counts = next;
  const stored = JSON.stringify(Object.fromEntries(next));
  save = save.then(() => AsyncStorage.setItem(STORAGE_KEY, stored)).catch(() => {});
}
