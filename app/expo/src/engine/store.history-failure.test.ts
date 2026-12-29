/// <reference types="bun-types/test" />

import { expect, mock, test } from "bun:test";
import type { HistoryItem, HistoryPage, ImagePreviewResult } from "./types";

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
  clearHistoryPreviews: async (): Promise<void> => {},
  exportHistoryImagePreview: async (): Promise<ImagePreviewResult> => ({ uri: "file:///preview.png" }),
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
    clearHistoryPreviews: () => engineCalls.clearHistoryPreviews(),
    exportHistoryImagePreview: () => engineCalls.exportHistoryImagePreview(),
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

function imagePage(id: string): HistoryPage {
  const item: HistoryItem = {
    id,
    revision: "1",
    kind: "image",
    origin: { kind: "local_system" },
    created_at_ms: 1,
    updated_at_ms: 1,
    expires_at_ms: 0,
    tags: [],
    parts: [{ kind: "representation", mime: "image/png", size: 4, available: true }],
    total_bytes: 4,
    sync_state: "local",
  };
  return { items: [item], history_revision: "rev-2", next_cursor: "next-page" };
}

test("partial native cleanup failure clears stale previews and permits regeneration", async () => {
  const page = imagePage("cleanup-image");
  let exports = 0;
  engineCalls.listHistory = async () => page;
  engineCalls.exportHistoryImagePreview = async () => ({ uri: `file:///preview-${++exports}.png` });
  engineCalls.clearHistoryPreviews = async () => {
    // The native operation may remove previews before returning an inbox error.
    throw new Error("private inbox cleanup unavailable");
  };
  useEngineStore.setState({ mode: "live", bootStage: "main", queryText: "" });
  await useEngineStore.getState().refreshHistory();
  expect(useEngineStore.getState().records[0]?.fileUri).toBe("file:///preview-1.png");
  useEngineStore.setState({ loadingMore: true });

  await expect(useEngineStore.getState().clearPreviews()).rejects.toThrow("private inbox cleanup unavailable");
  expect(useEngineStore.getState().records[0]?.fileUri).toBeUndefined();
  expect(useEngineStore.getState().loadingMore).toBe(false);
  expect(useEngineStore.getState().rawHistory).toEqual(page.items);
  await useEngineStore.getState().refreshHistory();
  expect(useEngineStore.getState().records[0]?.fileUri).toBe("file:///preview-2.png");

  engineCalls.clearHistoryPreviews = async () => {};
  await useEngineStore.getState().clearPreviews();
  expect(useEngineStore.getState().records[0]?.fileUri).toBeUndefined();
  await useEngineStore.getState().refreshHistory();
  expect(useEngineStore.getState().records[0]?.fileUri).toBe("file:///preview-3.png");
});

test("a preview response from before cleanup cannot repopulate the cache", async () => {
  const page = imagePage("in-flight-preview");
  engineCalls.listHistory = async () => page;
  let deliver!: (result: ImagePreviewResult) => void;
  let started!: () => void;
  const requestStarted = new Promise<void>((resolve) => { started = resolve; });
  engineCalls.exportHistoryImagePreview = () => new Promise((resolve) => {
    deliver = resolve;
    started();
  });
  engineCalls.clearHistoryPreviews = async () => {};
  useEngineStore.setState({ mode: "live", bootStage: "main", queryText: "" });
  const refresh = useEngineStore.getState().refreshHistory();
  await requestStarted;
  await useEngineStore.getState().clearPreviews();

  deliver({ uri: "file:///deleted-preview.png" });
  await refresh;
  engineCalls.exportHistoryImagePreview = async () => ({ uri: "file:///regenerated-preview.png" });
  await useEngineStore.getState().refreshHistory();
  expect(useEngineStore.getState().records[0]?.fileUri).toBe("file:///regenerated-preview.png");
});

test("remote keyword search covers the same remote origins as the unfiltered remote list", async () => {
  let captured: any;
  (engineCalls as any).searchHistory = async (request: unknown) => {
    captured = request;
    return { hits: [], history_revision: "rev-2" };
  };
  useEngineStore.setState({
    mode: "live",
    bootStage: "main",
    devices: [],
    queryText: "needle",
    queryTags: [],
    queryKinds: [],
    queryDateFilter: "all",
    querySourceFilter: "remote",
  });

  await useEngineStore.getState().refreshHistory();

  expect(captured.query.sources).toEqual([{ kind: "remote_device" }, { kind: "external" }]);
});
