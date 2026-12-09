#!/usr/bin/env node
// Shared schema sanitization, merge, and summary helpers for PR-specific
// AI UI Preview seed overlays (covering SeedDocument domains:
// history, quick-panel, and devices).

const VALID_ENTRY_KINDS = new Set(["text", "code", "image", "file", "files", "directory"]);
const VALID_QUICK_KINDS = new Set(["文本", "代码", "链接", "图片", "文件", "文件夹", "富文本"]);
const VALID_TAG_COLORS = new Set(["blue", "green", "purple", "orange", "red", "yellow", "pink", "gray"]);
const VALID_DEVICE_KINDS = new Set(["computer", "phone", "unknown"]);
const VALID_DEVICE_OS = new Set(["macos", "darwin", "windows", "linux", "android", "ios", "unknown"]);
const VALID_LAYOUTS = new Set(["list", "grid"]);
const MAX_ITEMS_PER_SECTION = 4;

function slugifyId(raw, fallback) {
  const cleaned = String(raw || "")
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
  return cleaned || fallback;
}

function clampString(raw, maxLen) {
  if (typeof raw !== "string") return "";
  return raw.slice(0, maxLen);
}

function clampTrimmed(raw, maxLen) {
  if (typeof raw !== "string") return "";
  return raw.trim().slice(0, maxLen);
}

function sanitizeTagsList(raw) {
  if (!Array.isArray(raw)) return [];
  const out = [];
  for (const item of raw) {
    const tag = clampTrimmed(item, 24);
    if (tag && !out.includes(tag)) out.push(tag);
    if (out.length >= 6) break;
  }
  return out;
}

function sanitizeEntry(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  // Preserve leading/trailing whitespace and LF/CRLF in title and text so
  // whitespace-normalization or multi-line PRs can be reproduced faithfully.
  const title = clampString(raw.title ?? raw.Title ?? "", 240);
  const text = clampString(raw.text ?? raw.Text ?? "", 2000);
  if (!title && !text) return null;

  const rawKind = clampTrimmed(raw.kind ?? raw.Kind ?? "text", 20).toLowerCase();
  const kind = VALID_ENTRY_KINDS.has(rawKind) ? rawKind : "text";
  const effectiveText = text || title;
  const effectiveTitle = title || effectiveText.slice(0, 80);

  return {
    id: slugifyId(raw.id ?? raw.ID, `custom-entry-${idx + 1}`),
    title: effectiveTitle,
    text: effectiveText,
    source: clampTrimmed(raw.source ?? raw.Source ?? "local", 32) || "local",
    date: clampTrimmed(raw.date ?? raw.Date ?? "今天 10:55", 24) || "今天 10:55",
    size: clampTrimmed(raw.size ?? raw.Size ?? `${effectiveText.length} 个字符`, 48) || `${effectiveText.length} 个字符`,
    sourceAppName: clampTrimmed(raw.sourceAppName ?? raw.SourceAppName ?? "Notion", 32) || "Notion",
    sourceAppId: clampTrimmed(raw.sourceAppId ?? raw.SourceAppID ?? "notion.id", 64) || "notion.id",
    sourceAppIcon: clampTrimmed(raw.sourceAppIcon ?? raw.SourceAppIcon ?? "notion", 24) || "notion",
    kind,
    tags: sanitizeTagsList(raw.tags ?? raw.Tags),
    pinned: Boolean(raw.pinned ?? raw.Pinned),
  };
}

function sanitizeQuickEntry(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const title = clampString(raw.Title ?? raw.title ?? "", 240);
  const text = clampString(raw.Text ?? raw.text ?? "", 2000);
  if (!title && !text) return null;

  const rawKind = clampTrimmed(raw.Kind ?? raw.kind ?? "文本", 16);
  const kind = VALID_QUICK_KINDS.has(rawKind) ? rawKind : "文本";
  const effectiveText = text || title;
  const effectiveTitle = title || effectiveText.slice(0, 80);

  const out = {
    ID: slugifyId(raw.ID ?? raw.id, `custom-quick-${idx + 1}`),
    Title: effectiveTitle,
    Text: effectiveText,
    Kind: kind,
    Source: clampTrimmed(raw.Source ?? raw.source ?? "本机", 32) || "本机",
    Age: clampTrimmed(raw.Age ?? raw.age ?? "刚刚", 20) || "刚刚",
    Tags: sanitizeTagsList(raw.Tags ?? raw.tags),
  };
  if (raw.Favorite ?? raw.favorite) out.Favorite = true;
  if (raw.Lost ?? raw.lost) out.Lost = true;
  return out;
}

function sanitizeTag(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const name = clampTrimmed(raw.name ?? raw.Name ?? raw.id ?? raw.ID ?? "", 24);
  if (!name) return null;
  const id = clampTrimmed(raw.id ?? raw.ID ?? name, 24) || `tag-${idx + 1}`;
  const rawColor = clampTrimmed(raw.color ?? raw.Color ?? "blue", 16).toLowerCase();
  const color = VALID_TAG_COLORS.has(rawColor) ? rawColor : "blue";
  return {
    id,
    name,
    color,
    sidebar: raw.sidebar !== undefined ? Boolean(raw.sidebar) : true,
  };
}

function sanitizeBinding(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const id = slugifyId(raw.id ?? raw.ID, `binding-${idx + 1}`);
  const latency = Number(raw.latencyMs ?? raw.LatencyMs ?? 0);
  return {
    id,
    instanceId: clampTrimmed(raw.instanceId ?? raw.InstanceID ?? "builtin.tailcat", 48) || "builtin.tailcat",
    state: clampTrimmed(raw.state ?? raw.State ?? "approved", 24) || "approved",
    connection: clampTrimmed(raw.connection ?? raw.Connection ?? "direct", 24) || "direct",
    connectionPath: clampTrimmed(raw.connectionPath ?? raw.ConnectionPath ?? "", 64),
    lastError: clampTrimmed(raw.lastError ?? raw.LastError ?? "", 160),
    syncEnabled: raw.syncEnabled !== undefined ? Boolean(raw.syncEnabled) : true,
    latencyMs: Number.isFinite(latency) ? Math.max(0, Math.min(60000, Math.round(latency))) : 0,
  };
}

function sanitizeDevice(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const name = clampTrimmed(raw.name ?? raw.Name ?? "", 48);
  if (!name) return null;
  const id = slugifyId(raw.id ?? raw.ID, `custom-dev-${idx + 1}`);
  if (id === "local") return null;
  const rawKind = clampTrimmed(raw.kind ?? raw.Kind ?? "computer", 16).toLowerCase();
  const rawOs = clampTrimmed(raw.os ?? raw.OS ?? "macos", 16).toLowerCase();
  const bindings = (Array.isArray(raw.bindings ?? raw.Bindings) ? (raw.bindings ?? raw.Bindings) : [])
    .slice(0, 3)
    .map(sanitizeBinding)
    .filter(Boolean);
  return {
    id,
    name,
    userName: clampTrimmed(raw.userName ?? raw.UserName ?? "", 48),
    reportedName: clampTrimmed(raw.reportedName ?? raw.ReportedName ?? name, 48) || name,
    kind: VALID_DEVICE_KINDS.has(rawKind) ? rawKind : "computer",
    os: VALID_DEVICE_OS.has(rawOs) ? rawOs : "unknown",
    fingerprint: clampTrimmed(raw.fingerprint ?? raw.Fingerprint ?? `FP-${idx + 1}A2B-3C4D`, 48),
    online: raw.online !== undefined ? Boolean(raw.online) : Boolean(raw.Online),
    bindings,
  };
}

function sanitizeSyncChannel(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const id = clampTrimmed(raw.id ?? raw.ID ?? "", 48);
  if (!id) return null;
  return {
    id,
    implementationId: clampTrimmed(raw.implementationId ?? raw.ImplementationID ?? id, 48) || id,
    transportKind: clampTrimmed(raw.transportKind ?? raw.TransportKind ?? "peer_sessions", 32) || "peer_sessions",
    state: clampTrimmed(raw.state ?? raw.State ?? "running", 24) || "running",
    pairing: Boolean(raw.pairing ?? raw.Pairing),
    externalChannels: Boolean(raw.externalChannels ?? raw.ExternalChannels),
  };
}

function sanitizeChannel(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const name = clampTrimmed(raw.name ?? raw.Name ?? "", 48);
  if (!name) return null;
  return {
    id: slugifyId(raw.id ?? raw.ID, `custom-ch-${idx + 1}`),
    name,
    backendId: clampTrimmed(raw.backendId ?? raw.BackendID ?? "plugin.webdav", 48) || "plugin.webdav",
    lastError: clampTrimmed(raw.lastError ?? raw.LastError ?? "", 160),
    enabled: raw.enabled !== undefined ? Boolean(raw.enabled) : true,
    autoApply: Boolean(raw.autoApply ?? raw.AutoApply),
    remoteRevocation: Boolean(raw.remoteRevocation ?? raw.RemoteRevocation),
  };
}

function sanitizePending(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const name = clampTrimmed(raw.name ?? raw.Name ?? "", 48);
  if (!name) return null;
  const paths = (Array.isArray(raw.paths ?? raw.Paths) ? (raw.paths ?? raw.Paths) : [])
    .slice(0, 2)
    .map(sanitizeBinding)
    .filter(Boolean);
  return {
    id: slugifyId(raw.id ?? raw.ID, `custom-pending-${idx + 1}`),
    name,
    fingerprint: clampTrimmed(raw.fingerprint ?? raw.Fingerprint ?? `PEND-${idx + 1}F9E`, 48),
    byCode: Boolean(raw.byCode ?? raw.ByCode),
    paths,
  };
}

function sanitizeCandidate(raw, idx) {
  if (!raw || typeof raw !== "object") return null;
  const name = clampTrimmed(raw.name ?? raw.Name ?? "", 48);
  if (!name) return null;
  return {
    id: slugifyId(raw.id ?? raw.ID, `custom-cand-${idx + 1}`),
    name,
    introducer: clampTrimmed(raw.introducer ?? raw.Introducer ?? "工作电脑", 48) || "工作电脑",
    backendId: clampTrimmed(raw.backendId ?? raw.BackendID ?? "builtin.tailcat", 48) || "builtin.tailcat",
  };
}

export function sanitizeSeedOverlay(raw) {
  if (!raw || typeof raw !== "object") return null;

  const entries = (Array.isArray(raw.entries) ? raw.entries : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeEntry)
    .filter(Boolean);
  const quickEntries = (Array.isArray(raw.quickEntries) ? raw.quickEntries : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeQuickEntry)
    .filter(Boolean);
  const tags = (Array.isArray(raw.tags) ? raw.tags : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeTag)
    .filter(Boolean);
  const devices = (Array.isArray(raw.devices) ? raw.devices : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeDevice)
    .filter(Boolean);
  const syncChannels = (Array.isArray(raw.syncChannels) ? raw.syncChannels : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeSyncChannel)
    .filter(Boolean);
  const channels = (Array.isArray(raw.channels) ? raw.channels : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeChannel)
    .filter(Boolean);
  const pending = (Array.isArray(raw.pending) ? raw.pending : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizePending)
    .filter(Boolean);
  const candidates = (Array.isArray(raw.candidates) ? raw.candidates : [])
    .slice(0, MAX_ITEMS_PER_SECTION)
    .map(sanitizeCandidate)
    .filter(Boolean);

  const out = {};
  const reason = clampTrimmed(raw.reason ?? "", 240);
  if (reason) out.reason = reason;

  const selected = clampTrimmed(raw.selected ?? "", 48);
  if (selected) out.selected = slugifyId(selected, selected);

  const rawLayout = clampTrimmed(raw.layout ?? "", 16).toLowerCase();
  if (VALID_LAYOUTS.has(rawLayout)) out.layout = rawLayout;

  if (entries.length > 0) out.entries = entries;
  if (quickEntries.length > 0) out.quickEntries = quickEntries;
  if (tags.length > 0) out.tags = tags;
  if (devices.length > 0) out.devices = devices;
  if (syncChannels.length > 0) out.syncChannels = syncChannels;
  if (channels.length > 0) out.channels = channels;
  if (pending.length > 0) out.pending = pending;
  if (candidates.length > 0) out.candidates = candidates;

  return hasOverlayData(out) ? out : null;
}

export function countOverlayItems(overlay) {
  if (!overlay || typeof overlay !== "object") return 0;
  const keys = ["entries", "quickEntries", "tags", "devices", "syncChannels", "channels", "pending", "candidates"];
  return keys.reduce((sum, key) => sum + (Array.isArray(overlay[key]) ? overlay[key].length : 0), 0);
}

export function hasOverlayData(overlay) {
  return countOverlayItems(overlay) > 0;
}

function mergeById(prependItems, existingItems, getId) {
  const seen = new Set();
  const out = [];
  for (const item of [...(prependItems || []), ...(existingItems || [])]) {
    const id = getId(item);
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(item);
  }
  return out;
}

function appendUniqueById(existingItems, extraItems, getId) {
  const seen = new Set((existingItems || []).map(getId).filter(Boolean));
  const out = [...(existingItems || [])];
  for (const item of extraItems || []) {
    const id = getId(item);
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(item);
  }
  return out;
}

export function applySeedOverlay(baseSeed, overlay) {
  if (!overlay || !hasOverlayData(overlay)) return baseSeed;
  const next = { ...baseSeed };

  if (Array.isArray(overlay.entries) && overlay.entries.length > 0) {
    next.entries = mergeById(overlay.entries, next.entries, (e) => e.id);
    if (!overlay.selected) {
      next.selected = overlay.entries[0].id;
    }
  }
  if (Array.isArray(overlay.quickEntries) && overlay.quickEntries.length > 0) {
    next.quickEntries = mergeById(overlay.quickEntries, next.quickEntries, (e) => e.ID);
  }
  if (Array.isArray(overlay.tags) && overlay.tags.length > 0) {
    next.tags = appendUniqueById(next.tags, overlay.tags, (t) => t.id);
  }
  if (Array.isArray(overlay.devices) && overlay.devices.length > 0) {
    next.devices = mergeById(overlay.devices, next.devices, (d) => d.id);
  }
  if (Array.isArray(overlay.syncChannels) && overlay.syncChannels.length > 0) {
    next.syncChannels = mergeById(overlay.syncChannels, next.syncChannels, (s) => s.id);
  }
  if (Array.isArray(overlay.channels) && overlay.channels.length > 0) {
    next.channels = mergeById(overlay.channels, next.channels, (c) => c.id);
  }
  if (Array.isArray(overlay.pending) && overlay.pending.length > 0) {
    next.pending = mergeById(overlay.pending, next.pending, (p) => p.id);
  }
  if (Array.isArray(overlay.candidates) && overlay.candidates.length > 0) {
    next.candidates = mergeById(overlay.candidates, next.candidates, (c) => c.id);
  }
  if (overlay.layout) {
    next.layout = overlay.layout;
  }
  if (overlay.selected && Array.isArray(next.entries) && next.entries.some((e) => e.id === overlay.selected)) {
    next.selected = overlay.selected;
  }
  return next;
}

export function summarizeSeedForPrompt(seed) {
  if (!seed || typeof seed !== "object") return "(seed unavailable)";
  const lines = [];
  const entries = Array.isArray(seed.entries) ? seed.entries : [];
  lines.push(`history entries (${entries.length} total, top 8):`);
  for (const e of entries.slice(0, 8)) {
    const titlePreview = JSON.stringify(String(e.title || "").slice(0, 60));
    lines.push(`  - id=${e.id} | kind=${e.kind || "text"} | title=${titlePreview} | pinned=${Boolean(e.pinned)} | tags=[${(e.tags || []).join(",")}]`);
  }
  const quickEntries = Array.isArray(seed.quickEntries) ? seed.quickEntries : [];
  lines.push(`quickEntries (${quickEntries.length} total):`);
  for (const q of quickEntries.slice(0, 6)) {
    const titlePreview = JSON.stringify(String(q.Title || "").slice(0, 50));
    lines.push(`  - ID=${q.ID} | Kind=${q.Kind} | Title=${titlePreview} | Favorite=${Boolean(q.Favorite)} | Lost=${Boolean(q.Lost)}`);
  }
  const tags = Array.isArray(seed.tags) ? seed.tags : [];
  lines.push(`tags: ${tags.map((t) => `${t.id}(${t.color})`).join(", ") || "(none)"}`);
  const devices = Array.isArray(seed.devices) ? seed.devices : [];
  if (devices.length > 0) {
    lines.push(`custom devices: ${devices.map((d) => `${d.id}:${d.name}(online=${Boolean(d.online)})`).join(", ")}`);
  } else {
    lines.push("devices: desktopdemo default fixtures (local + paired Windows/Linux/Phone + pending + candidates)");
  }
  return lines.join("\n");
}
