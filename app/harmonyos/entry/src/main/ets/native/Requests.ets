import { Binding, Device, History, Item, pending, reviewScope } from '../Engine';
import { invoke } from './Bridge';

interface TagFilter { tags: string[] }
interface Query { text_terms: string[] }
interface Hit { item: Item }
interface Hits { hits?: Hit[]; next_cursor?: string }
export async function records(search: string, cursor: string): Promise<History> {
  if (search.length === 0) {
    const page = await invoke<History>('history', JSON.stringify({ limit: 20, cursor: cursor }));
    if (cursor || !page.items?.length) return page;
    if (!page.next_cursor) {
      page.items.sort((a: Item, b: Item) => Number(!!b.tags?.includes('pinned')) - Number(!!a.tags?.includes('pinned')));
      return page;
    }
    // As on iOS, only merge the pinned window for the same history revision.
    const pinned = await invoke<History>('history', JSON.stringify({ limit: 20, filter: { tags: ['pinned'] } as TagFilter }));
    if (pinned.items?.length && pinned.history_revision === page.history_revision) {
      const ids = new Set<string>(pinned.items.map((item: Item) => item.id));
      page.items = pinned.items.concat(page.items.filter((item: Item) => !ids.has(item.id)));
    }
    return page;
  }
  const result = await invoke<Hits>('search', JSON.stringify({
    limit: 20, cursor: cursor, query: { text_terms: [search] } as Query
  }));
  const page: History = { items: (result.hits ?? []).map((h: Hit) => h.item), next_cursor: result.next_cursor };
  return page;
}

interface BindingReview { id: string; expected_revision: number }

export function approve(device: Device, lanOnly: boolean): Promise<Device> {
  if (!device.fingerprint || device.lan_request_id || pending(device).length === 0) {
    return Promise.reject(new Error('conflict'));
  }
  const reviewed = pending(device).map((b: Binding): BindingReview => {
    return { id: b.id, expected_revision: b.revision };
  });
  return invoke<Device>('approve', JSON.stringify({
    id: device.id, expected_revision: device.revision,
    expected_fingerprint: device.fingerprint, bindings: reviewed,
    pairing_scope: reviewScope(device, lanOnly)
  }));
}
