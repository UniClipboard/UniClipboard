import { create } from "zustand";
import type { ClipboardItem } from "@/types/clipboard";
import { SendSession } from "./sendSession";

type SendSheetRequest = { item: ClipboardItem; draftText?: never; fromSystemShare?: boolean } | { item?: never; draftText: string };
export type SendSheetEntry = SendSheetRequest & { sendSession: SendSession };

export const useSendSheetStore = create<{
  queue: SendSheetEntry[];
  open: (request: SendSheetRequest, position?: "next" | "end") => void;
  finish: () => void;
}>((set) => ({
  queue: [],
  open: (request, position = "end") => set((state) => {
    const existing = state.queue.find((entry) => request.item
      ? entry.item?.profileHash === request.item.profileHash && entry.sendSession.fromSystemShare === !!request.fromSystemShare
      : entry.draftText === request.draftText);
    if (existing && (position === "end" || existing === state.queue[0])) return state;

    const entry = existing ?? { ...request, sendSession: new SendSession(request.item && request.fromSystemShare) };
    const [current, ...waiting] = state.queue;
    if (position === "next" && current) {
      return { queue: [current, entry, ...waiting.filter((queued) => queued !== entry)] };
    }
    return { queue: [...state.queue, entry] };
  }),
  finish: () => set(({ queue }) => ({ queue: queue.slice(1) })),
}));
