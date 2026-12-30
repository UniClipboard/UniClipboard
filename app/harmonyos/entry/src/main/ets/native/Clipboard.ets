import { buffer, util } from '@kit.ArkTS';
import { pasteboard } from '@kit.BasicServicesKit';
import { fileIo as fs } from '@kit.CoreFileKit';
import { image } from '@kit.ImageKit';
import { formats, invoke } from './Bridge';

interface Ticket { token: string; lease_id: string }
interface ClipboardPreview { image?: boolean; text: string; truncated: boolean }
interface Copy { ticket: Ticket; preview: ClipboardPreview }
export interface Paste { text: string; file: string; bitmap: boolean; mime: string }
interface Offer { token: string }
interface Capture { action: string; token: string; mime: string; max_bytes: number }

const PNG = 'image/png';
const MAX_PNG = 64 * 1024 * 1024;

function checkPixels(size: image.Size): void {
  if (size.width * size.height > 16777216 || size.width > 8192 || size.height > 8192) {
    throw new Error('limit_exceeded');
  }
}

// Cleanup accepts only names minted here. Never pass an incoming URI to unlink.
export async function discardTemp(cache: string, name: string): Promise<void> {
  if (!/^(paste|apply)-[0-9a-fA-F-]{36}\.(png|jpeg|gif|webp|heic|heif|tiff)$/.test(name)) return;
  try {
    await fs.unlink(cache + '/' + name);
  } catch {
    // The OS may reclaim a cache entry independently.
  }
}

async function readEncoded(data: pasteboard.PasteData, token: string, limit: number): Promise<ArrayBuffer> {
  for (let i = 0; i < data.getRecordCount(); i++) {
    const record = data.getRecord(i);
    if (!record.getValidTypes([token]).includes(token)) continue;
    const payload = await record.getData(token);
    if (!(payload instanceof ArrayBuffer)) throw new Error('unsupported');
    if (payload.byteLength > limit) throw new Error('limit_exceeded');
    return payload;
  }
  throw new Error('unsupported');
}

export async function readPaste(cache: string): Promise<Paste> {
  const data = await pasteboard.getSystemPasteboard().getData();
  const text = data.getPrimaryText();
  if (text) return { text: text, file: '', bitmap: false, mime: '' };
  const offers = data.getMimeTypes().map((type: string): Offer => { return { token: type }; });
  const decision = await invoke<Capture>('capture', JSON.stringify({
    offers: offers, supported: formats, owner_ordered: false, host_max_bytes: MAX_PNG,
    bitmap_available: data.hasType(pasteboard.MIMETYPE_PIXELMAP)
  }));
  const encoded = decision.action === 'read_encoded';
  if (decision.action === 'reject') throw new Error('unsupported');
  if (!encoded && decision.action !== 'derived_bitmap_png') throw new Error('no_clip');
  const name = 'paste-' + util.generateRandomUUID() + '.' + (encoded ? decision.mime.slice(6) : 'png');
  const file = await fs.open(cache + '/' + name, fs.OpenMode.CREATE | fs.OpenMode.WRITE_ONLY);
  try {
    if (encoded) {
      const bytes = await readEncoded(data, decision.token, decision.max_bytes);
      if (await fs.write(file.fd, bytes) !== bytes.byteLength) throw new Error('unavailable');
    } else {
      const pixels = data.getPrimaryPixelMap();
      const packer = image.createImagePacker();
      try {
        checkPixels((await pixels.getImageInfo()).size);
        await packer.packToFile(pixels, file.fd, { format: PNG, quality: 100 });
        if ((await fs.stat(file.fd)).size > MAX_PNG) throw new Error('limit_exceeded');
      } finally {
        await packer.release();
        await pixels.release();
      }
    }
    return { text: '', file: name, bitmap: !encoded, mime: encoded ? decision.mime : PNG };
  } catch (e) {
    await discardTemp(cache, name);
    throw new Error((e as Error).message);
  } finally {
    await fs.close(file);
  }
}

async function readFile(path: string): Promise<ArrayBuffer> {
  const file = await fs.open(path, fs.OpenMode.READ_ONLY);
  try {
    const size = (await fs.stat(file.fd)).size;
    if (size <= 0 || size > MAX_PNG) throw new Error('limit_exceeded');
    const bytes = new ArrayBuffer(size);
    if (await fs.read(file.fd, bytes) !== size) throw new Error('unavailable');
    return bytes;
  } finally {
    await fs.close(file);
  }
}

async function decode(bytes: ArrayBuffer): Promise<image.PixelMap> {
  const src = image.createImageSource(bytes);
  try {
    checkPixels((await src.getImageInfo()).size);
    return await src.createPixelMap();
  } finally {
    await src.release();
  }
}

function offer(text: string, bytes?: ArrayBuffer, pixels?: image.PixelMap): pasteboard.PasteData {
  if (bytes && pixels) {
    const values: Record<string, pasteboard.ValueType> = {};
    values[pasteboard.MIMETYPE_PIXELMAP] = pixels;
    values[PNG] = bytes;
    return pasteboard.createData(values);
  }
  return pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, text);
}

export async function copyContent(cache: string, id: string, receipt: string, current: () => boolean, granted: boolean): Promise<boolean> {
  const pb = pasteboard.getSystemPasteboard();
  const generation = pb.getChangeCount();
  const name = 'apply-' + util.generateRandomUUID() + '.png';
  const path = cache + '/' + name;
  const copy = await invoke<Copy>('copy', JSON.stringify({ id: id, receipt: receipt, image_path: path }));
  let outcome = 'failed';
  let pixels: image.PixelMap | undefined = undefined;
  try {
    if (copy.preview.truncated) throw new Error('limit_exceeded');
    const bytes = copy.preview.image ? await readFile(path) : undefined;
    if (bytes) pixels = await decode(bytes);
    const data = offer(copy.preview.text, bytes, pixels);
    const props = data.getProperty();
    props.shareOption = pasteboard.ShareOption.LOCALDEVICE;
    data.setProperty(props);
    if (!current() || generation !== pb.getChangeCount()) {
      outcome = 'deferred';
      throw new Error('conflict');
    }
    await pb.setData(data);
    outcome = 'deferred';
    if (!current() || pb.getChangeCount() !== generation + 1) throw new Error('conflict');
    // A manual write is possible before the paste control grants read access.
    // Never try an unauthorized read or count that write as verified.
    if (!granted) return false;
    try {
      const written = await pb.getData();
      const matches = bytes ? buffer.compare(new Uint8Array(bytes), new Uint8Array(await readEncoded(written, PNG, MAX_PNG))) === 0 :
        written.getPrimaryText() === copy.preview.text;
      if (!matches || !current() || pb.getChangeCount() !== generation + 1) throw new Error('conflict');
    } catch {
      throw new Error('unverified');
    }
    outcome = 'applied';
    return true;
  } finally {
    try {
      await invoke<void>('finishCopy', JSON.stringify({
        token: copy.ticket.token, lease_id: copy.ticket.lease_id, outcome: outcome
      }));
    } finally {
      if (copy.preview.image) await discardTemp(cache, name);
      await pixels?.release();
    }
  }
}

// An edited excerpt is a new user-authored value. It must not mark a history
// item or an incoming receipt as applied.
export async function copyDraft(text: string, active: () => boolean, granted: boolean): Promise<boolean> {
  if (!text || !active()) throw new Error('invalid_argument');
  const board = pasteboard.getSystemPasteboard();
  const before = board.getChangeCount();
  const data = offer(text);
  const props = data.getProperty();
  props.shareOption = pasteboard.ShareOption.LOCALDEVICE;
  data.setProperty(props);
  if (!active() || before !== board.getChangeCount()) throw new Error('conflict');
  await board.setData(data);
  if (!active() || board.getChangeCount() !== before + 1) throw new Error('conflict');
  if (!granted) return false;
  try {
    const written = await board.getData();
    if (!active() || board.getChangeCount() !== before + 1 || written.getPrimaryText() !== text) {
      throw new Error('unverified');
    }
    return true;
  } catch {
    throw new Error('unverified');
  }
}
