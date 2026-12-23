import { type ClipboardContentType } from "@/types/api";
import { type ClipboardItem, HistorySyncStatus } from "@/types/clipboard";
import type { EngineDevice, HistoryItem, ImagePreviewResult, PartDescriptor, TextPreview } from "./types";

function mapKindToContentType(item: HistoryItem): ClipboardContentType {
  switch (item.kind) {
    case "image":
      return "Image";
    case "files":
    case "file":
      return item.parts.filter((p) => p.kind === "file").length > 1 ? "Group" : "File";
    case "directory":
    case "directory_reference":
      return "Group";
    case "mixed":
      return item.parts.some((p) => p.kind === "file") ? "Group" : "Text";
    case "text":
    case "html":
    default:
      return "Text";
  }
}

export function mapEngineHistoryItem(
  item: HistoryItem,
  deviceNames: ReadonlyMap<string, string>,
  preview?: TextPreview,
  imagePreview?: ImagePreviewResult,
  fallbackSearchText?: string,
  files?: PartDescriptor[],
): ClipboardItem {
  const type = mapKindToContentType(item);
  const fileParts = item.parts.filter((p) => p.kind === "file");
  const isFolder = item.kind === "directory" || item.kind === "directory_reference";
  const onlyPart = item.parts.length === 1 && item.parts[0].available ? item.parts[0] : undefined;
  let photoMediaKind: "image" | "video" | undefined;
  if (onlyPart?.mime?.startsWith("image/")) {
    photoMediaKind = "image";
  } else if (onlyPart?.kind === "file") {
    if (onlyPart.mime?.startsWith("video/")) {
      photoMediaKind = "video";
    } else if ((!onlyPart.mime || onlyPart.mime === "application/octet-stream") && files?.length === 1) {
      const name = files[0].name ?? "";
      if (/\.(png|jpe?g|heic|heif|gif|tiff?|webp)$/i.test(name)) photoMediaKind = "image";
      else if (/\.(mp4|mov|m4v)$/i.test(name)) photoMediaKind = "video";
    }
  }
  const primaryName = imagePreview?.part?.name || files?.[0]?.name;
  const title = primaryName && fileParts.length > 1
    ? `${primaryName} (+${fileParts.length - 1})`
    : primaryName;

  const displayText =
    fallbackSearchText && fallbackSearchText.length > 0
      ? fallbackSearchText
      : preview?.text && preview.text.length > 0
        ? preview.text
        : title ?? (type === "Text" ? "" : `[${type}]`);

  const tags = item.tags ?? [];
  const originDeviceName =
    item.origin.kind === "remote_device" && item.origin.device_id
      ? deviceNames.get(item.origin.device_id) ?? item.origin.device_id.slice(0, 8)
      : item.origin.kind === "migration"
        ? "v1"
        : item.origin.kind === "action"
          ? "Action"
          : item.source_application?.name;

  return {
    type,
    text: displayText,
    profileHash: item.id,
    hasData: type !== "Text" || Boolean(preview?.html),
    dataName: title,
    fileName: primaryName,
    isFolder,
    photoMediaKind,
    size: item.total_bytes || undefined,
    timestamp: item.last_seen_at_ms ?? item.created_at_ms,
    lastModified: item.updated_at_ms,
    lastAccessed: item.updated_at_ms,
    deviceName: originDeviceName,
    version: Number(item.revision) || 1,
    incarnationId: item.revision,
    starred: tags.includes("starred"),
    pinned: tags.includes("pinned"),
    tags,
    isDeleted: false,
    isLocalFileReady: item.parts.some((p) => p.available),
    syncStatus:
      item.sync_state === "sent" || item.sync_state === "synced"
        ? HistorySyncStatus.Synced
        : item.sync_state === "pending"
          ? HistorySyncStatus.NeedSync
          : HistorySyncStatus.LocalOnly,
    fileUri: imagePreview?.uri,
    from:
      item.origin.kind === "remote_device" || item.origin.kind === "external"
        ? "server"
        : undefined,
  };
}

export function buildDeviceNameMap(devices: readonly EngineDevice[]): Map<string, string> {
  const map = new Map<string, string>();
  for (const d of devices) {
    map.set(d.id, d.name || d.reported_name || d.id.slice(0, 8));
  }
  return map;
}
