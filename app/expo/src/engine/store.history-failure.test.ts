/// <reference types="bun-types/test" />

import { expect, mock, test } from "bun:test";
import type { HistoryPage } from "./types";

// The store imports React Native, zustand and the native bridge. Replace those
// runtime edges with minimal in-memory doubles so the real history logic runs.
mock.module("react-native", () => ({
  AppState: {
    currentState: "active",
    addEventListener: () => ({ remove: () => {} }),
  },
}));

mock.module("@react-native-async-storage/async-storage", () => ({
  default: {
    getItem: async () => null,
    setItem: async () => {},
    removeItem: async () => {},
  },
}));

mock.module("zustand", () => ({
  create: (init: (set: (...args: unknown[]) => void, get: () => any) => any) => {
    let state: any;
    const get = () => state;
    const set = (partial: any) => {
      const next = typeof partial === "function" ? partial(state) : partial;
      state = { ...state, ...next };
    };
    state = init(set, get);
    const hook: any = () => state;
    hook.getState = get;
    hook.setState = set;
    hook.subscribe = () => () => {};
    return hook;
  },
}));

mock.module("@/i18n", () => ({
  default: { t: (key: string) => key, language: "en" },
}));

const engineCalls = {
  listHistory: async (): Promise<HistoryPage> => ({
    items: [{
      id: "old-item",
      revision: "1",
      kind: "text",
      origin: { kind: "local_system" },
      created_at_ms: 1,
      updated_at_ms: 1,
      expires_at_ms: 0,
      tags: [],
      parts: [],
      total_bytes: 0,
      sync_state: "local",
    }],
    history_revision: "rev-1",
  }),
  searchHistory: async (): Promise<never> => {
    throw new Error("query has too many terms");
  },
};

mock.module("./nativeModule", () => ({
  isNativeEngineAvailable: () => true,
  parseEngineError: (err: unknown) => ({
    code: "invalid_query",
    message: err instanceof Error ? err.message : String(err),
  }),
  unicEngineNative: {
    listHistory: (...args: unknown[]) => engineCalls.listHistory(...(args as [])),
    searchHistory: (...args: unknown[]) => engineCalls.searchHistory(...(args as [])),
    listHistoryTags: async () => [],
    readHistoryTextPreview: async () => null,
    recordStartup: () => {},
  },
}));

const { useEngineStore } = await import("./store");

test("failed history query does not keep stale records under the new filter", async () => {
  useEngineStore.setState({ mode: "live", bootStage: "main" });
  const store = useEngineStore.getState();

  await store.refreshHistory();

  expect(useEngineStore.getState().records.map((record) => record.profileHash)).toEqual(["old-item"]);

  await useEngineStore.getState().setQueryFilters({
    text: "w1 w2 w3 w4 w5 w6 w7 w8 w9 w10 w11 w12 w13 w14 w15 w16 w17",
  });

  const after = useEngineStore.getState();
  expect(after.lastError?.message).toContain("too many terms");
  expect(after.records).toEqual([]);
  expect(after.rawHistory).toEqual([]);
});
