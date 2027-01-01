import { DeviceInfo, Snapshot } from '../Engine';
import { deviceInfo } from '@kit.BasicServicesKit';
import { request } from 'libunic.so';

interface Reply<T> {
  value: T;
  error?: string;
}

// Preserve request order up to the point where the host can safely detach
// a picker write or a cancellable invitation from the lifecycle queue.
let tail: Promise<void> = Promise.resolve();

function value<T>(raw: string): T {
  const reply: Reply<T> = JSON.parse(raw) as Reply<T>;
  if (reply.error) throw new Error(reply.error);
  return reply.value;
}

export function invoke<T>(method: string, body: string = ''): Promise<T> {
  const invitation = method === 'createCode' || method === 'ticket';
  const task = tail.then((): Promise<string> => request(invitation ? 'reserveInvitation' : method, body));
  // The report worker serializes its own journal. Leave the queue free to cancel it.
  if (method !== 'saveFile' && method !== 'reportAction') tail = task.then(() => {}).catch(() => {});
  const result = invitation ? task.then((raw: string) => request(method, value<string>(raw))) : task;
  return result.then((raw: string): T => value<T>(raw));
}

interface EngineConfig {
  data_dir: string;
  cache_dir: string;
  device_name: string;
  device_info: DeviceInfo;
  host_capabilities: Capabilities;
}

interface Capabilities { read_formats: string[]; write_formats: string[]; observe: string; apply: string }

export const formats: string[] = ['image/png', 'image/jpeg', 'image/gif', 'image/webp',
  'image/heic', 'image/heif', 'image/tiff'];

export function capabilities(granted: boolean): Capabilities {
  const text: string[] = ['text/plain'];
  const writable: string[] = granted ? ['text/plain', 'image/png'] : text;
  const readable: string[] = granted ? text.concat(formats) : [];
  return { read_formats: readable, write_formats: writable, observe: 'unavailable', apply: 'available' };
}

export function start(files: string, cache: string): Promise<Snapshot> {
  const opts: EngineConfig = {
    data_dir: files + '/unic',
    cache_dir: cache + '/unic',
    device_name: 'HarmonyOS',
    device_info: { kind: deviceInfo.deviceType === 'tablet' ? 'tablet' : 'phone', os: 'unknown' },
    host_capabilities: capabilities(false)
  };
  return invoke<Snapshot>('open', JSON.stringify(opts));
}
