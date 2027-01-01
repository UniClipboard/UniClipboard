import { camera, cameraPicker } from '@kit.CameraKit';
import { bundleManager, common } from '@kit.AbilityKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { fileUri } from '@kit.CoreFileKit';
import { scanBarcode, scanCore } from '@kit.ScanKit';
import { util } from '@kit.ArkTS';
import { Attachment, Binding, CacheUsage, Device, Discovery, Folder, History, Item, Navigation, PairCode, Part, Paste, Picture,
  Preview, QRCode, ReportPreview, ReportSession, ReportState, SearchPage, SearchQuery, Settings, Snapshot, Submission, UnicEngineRuntime } from './Engine';
import { capabilities, invoke, start } from './native/Bridge';
import { approve, records } from './native/Requests';
import { copyContent, copyDraft, discardTemp, readPaste } from './native/Clipboard';
import { chooseFile, choosePhoto, exportPart, savePhoto, shareDiagnostics, shareMedia, submit } from './native/Media';

interface Selection { id: string; expected_revision: number }

class NativeReports implements ReportSession {
  private id: string;
  constructor(id: string) { this.id = id; }
  prepare(): Promise<ReportPreview> {
    return invoke<ReportPreview>('reportAction', JSON.stringify({ id: this.id, action: 'prepare' }));
  }
  update(action: string, index: number): Promise<ReportState> {
    return invoke<ReportState>('reportAction', JSON.stringify({ id: this.id, action: action, index: index }));
  }
  close(): Promise<void> {
    return invoke<void>('reportsClose', JSON.stringify({ id: this.id }));
  }
}

class NativeRuntime implements UnicEngineRuntime {
  readonly navigation: Navigation = {};
  readonly pasteGrantRequired = true;
  private activation: number = 0;
  private host: common.UIAbilityContext;
  constructor(host: common.UIAbilityContext) { this.host = host; }

  async start(): Promise<void> {
    const activation = ++this.activation;
    await start(this.host.filesDir, this.host.cacheDir);
    if (activation !== this.activation) return;
    await invoke<void>('caps', JSON.stringify(capabilities(false)));
    if (activation === this.activation) await invoke<void>('resume');
  }
  suspend(): Promise<void> { this.activation++; return invoke<void>('suspend'); }
  close(): Promise<void> { this.activation++; return invoke<void>('close'); }
  snapshot(force: boolean): Promise<Snapshot | null> { return invoke<Snapshot | null>(force ? 'state' : 'poll'); }
  history(cursor: string): Promise<History> { return records(cursor); }
  historyTags(): Promise<string[]> { return invoke<string[]>('historyTags'); }
  search(query: SearchQuery, cursor: string): Promise<SearchPage> {
    return invoke<SearchPage>('search', JSON.stringify({ limit: 50, cursor: cursor, query: query }));
  }
  preview(id: string, full: boolean): Promise<Preview> { return invoke<Preview>(full ? 'text' : 'preview', id); }
  async image(id: string): Promise<string> {
    const result = await invoke<Picture>('image', id);
    return fileUri.getUriFromPath(result.path);
  }
  files(id: string): Promise<Part[]> { return invoke<Part[]>('files', id); }
  folder(id: string): Promise<Folder> { return invoke<Folder>('folder', id); }
  updateTags(item: Item, tags: string[]): Promise<Item> {
    return invoke<Item>('tags', JSON.stringify({ id: item.id, expected_revision: item.revision, tags: tags }));
  }
  async openWeb(url: string): Promise<string> {
    await this.host.openLink(url);
    return '';
  }
  async openReports(active: () => boolean): Promise<ReportSession | null> {
    const bundle = await bundleManager.getBundleInfoForSelf(bundleManager.BundleFlag.GET_BUNDLE_INFO_DEFAULT);
    if (!active()) return null;
    const id = await invoke<string>('reportsOpen', JSON.stringify({
      version: bundle.versionName, build: String(bundle.versionCode)
    }));
    return new NativeReports(id);
  }
  shareDiagnostics(active: () => boolean): Promise<string> {
    return shareDiagnostics(this.host, active);
  }
  share(text: string, media: string[], active: () => boolean): Promise<string> {
    return shareMedia(this.host, text, media, active);
  }
  copyDraft(text: string, active: () => boolean, granted: boolean): Promise<boolean> {
    return copyDraft(text, active, granted);
  }
  async rename(peer: Device, name: string): Promise<void> {
    await invoke<Device>('rename', JSON.stringify({ id: peer.id, expected_revision: peer.revision, name: name }));
  }
  cacheUsage(): Promise<CacheUsage> { return invoke<CacheUsage>('fileCache'); }
  clearPreviews(): Promise<void> { return invoke<void>('clearPreviews'); }
  savePhoto(id: string, active: () => boolean): Promise<string> { return savePhoto(this.host, id, active); }
  remove(item: Item): Promise<void> {
    return invoke<void>('delete', JSON.stringify({ id: item.id, revision: item.revision }));
  }
  submit(text: string, file: Attachment | null, targets: string[]): Promise<Submission> {
    return submit(text, file?.uri ?? '', file?.asImage ?? false, file?.offered ?? '', targets);
  }
  resend(id: string, devices: string[]): Promise<Submission> {
    return invoke<Submission>('send', JSON.stringify({
      request_id: util.generateRandomUUID(), history_id: id, device_ids: devices
    }));
  }
  authorize(): Promise<void> { return invoke<void>('caps', JSON.stringify(capabilities(true))); }
  async paste(): Promise<Paste> {
    const value = await readPaste(this.host.cacheDir);
    if (!value.file) return { text: value.text };
    return { text: '', image: {
      name: value.bitmap ? '剪贴板位图转 PNG' : '剪贴板图片.' + value.mime.slice(6),
      uri: fileUri.getUriFromPath(this.host.cacheDir + '/' + value.file),
      temporary: value.file, asImage: true, offered: value.mime
    } };
  }
  copy(id: string, receipt: string, valid: () => boolean, granted: boolean): Promise<boolean> {
    return copyContent(this.host.cacheDir, id, receipt, valid, granted);
  }
  async choose(source: string): Promise<Attachment | null> {
    const photo = source !== 'file';
    let uri = '';
    if (source === 'camera') {
      const shot = await cameraPicker.pick(this.host, [cameraPicker.PickerMediaType.PHOTO],
        { cameraPosition: camera.CameraPosition.CAMERA_POSITION_BACK });
      if (shot.resultCode !== 0) return null;
      uri = shot.resultUri;
    } else {
      uri = photo ? await choosePhoto() : await chooseFile(this.host);
    }
    if (!uri) return null;
    return { uri: uri, name: new fileUri.FileUri(uri).name, asImage: photo };
  }
  async discard(file: Attachment): Promise<void> {
    if (file.temporary) await discardTemp(this.host.cacheDir, file.temporary);
  }
  exportPart(item: Item, part?: Part): Promise<boolean> { return exportPart(this.host, item, part); }
  settings(value: Settings): Promise<Settings> {
    return invoke<Settings>('settings', JSON.stringify({ value: value.value, expected_revision: value.revision }));
  }
  inviteCode(): Promise<PairCode> { return invoke<PairCode>('createCode'); }
  inviteQR(): Promise<QRCode> { return invoke<QRCode>('ticket'); }
  cancelCode(): Promise<void> { return invoke<void>('cancelCode'); }
  async scan(): Promise<string | null> {
    try {
      const result = await scanBarcode.startScanForResult(this.host, {
        scanTypes: [scanCore.ScanType.QR_CODE], enableAlbum: true
      });
      return result.originalValue.trim();
    } catch (error) {
      if ((error as BusinessError).code === scanCore.ScanErrorCode.SCAN_SERVICE_CANCELED) return null;
      throw error as Error;
    }
  }
  join(value: string): Promise<string> {
    const key = util.generateRandomUUID();
    if (value.startsWith('unic-pair:')) {
      return invoke<string>('joinTicket', JSON.stringify({ request_id: key, ticket: value }));
    }
    const code = value.replace(/[- ]/g, '');
    if (!/^[0-9]{6}$/.test(code)) return Promise.reject(new Error('invalid_argument'));
    return invoke<string>('joinCode', JSON.stringify({
      request_id: key, code: code.slice(0, 3) + '-' + code.slice(3)
    }));
  }
  async approve(peer: Device, local: boolean): Promise<void> { await approve(peer, local); }
  unpair(peer: Device): Promise<void> {
    return invoke<void>('unpair', JSON.stringify({ id: peer.id, expected_revision: peer.revision }));
  }
  async sync(link: Binding, enabled: boolean): Promise<void> {
    await invoke<Binding>('sync', JSON.stringify({ id: link.id, expected_revision: link.revision, enabled: enabled }));
  }
  nearby(action: string, token: string, handle: string = ''): Promise<Discovery> {
    return invoke<Discovery>('nearby', JSON.stringify({ action: action, window: token, handle: handle }));
  }
  async decide(peer: Device, allow: boolean, both: boolean): Promise<void> {
    const bindings = (peer.bindings ?? []).filter((b: Binding) => allow && (b.instance_id === 'engine:lan' ||
      (both && b.instance_id === 'builtin.tailcat' && b.state === 'pending')));
    if (!peer.lan_request_id || (allow && (bindings.length !== (both ? 2 : 1) ||
      !bindings.some((b: Binding) => b.instance_id === 'engine:lan')))) throw new Error('conflict');
    await invoke<Device>('approve', JSON.stringify({
      id: peer.id, expected_revision: peer.revision, lan_request_id: peer.lan_request_id,
      lan_action: allow ? 'allow' : peer.lan_request_sent ? 'cancel' : 'reject',
      expected_fingerprint: peer.trust === 'trusted' ? '' : peer.fingerprint,
      bindings: bindings.map((b: Binding): Selection => { return { id: b.id, expected_revision: b.revision }; })
    }));
  }
}

export let runtime: UnicEngineRuntime;
export function initialize(host: common.UIAbilityContext): void { runtime = new NativeRuntime(host); }
