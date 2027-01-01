import { bundleManager, common } from '@kit.AbilityKit';
import { deviceInfo } from '@kit.BasicServicesKit';
import { systemShare } from '@kit.ShareKit';
import { uniformTypeDescriptor } from '@kit.ArkData';
import { fileIo as fs, fileUri, picker } from '@kit.CoreFileKit';
import { image } from '@kit.ImageKit';
import { photoAccessHelper } from '@kit.MediaLibraryKit';
import { util } from '@kit.ArkTS';
import { Item, Part, Submission } from '../Engine';
import { invoke } from './Bridge';

export async function choosePhoto(): Promise<string> {
  const options = new photoAccessHelper.PhotoSelectOptions();
  options.MIMEType = photoAccessHelper.PhotoViewMIMETypes.IMAGE_TYPE;
  options.maxSelectNumber = 1;
  const result = await new photoAccessHelper.PhotoViewPicker().select(options);
  return result.photoUris[0] ?? '';
}

export async function chooseFile(host: common.UIAbilityContext): Promise<string> {
  const options = new picker.DocumentSelectOptions();
  options.maxSelectNumber = 1;
  const uris = await new picker.DocumentViewPicker(host).select(options);
  return uris[0] ?? '';
}

async function imageType(fd: number): Promise<string> {
  const src = image.createImageSource(fd);
  try {
    const type = (await src.getImageInfo()).mimeType;
    if (!type?.startsWith('image/')) throw new Error('unsupported');
    return type;
  } finally {
    await src.release();
  }
}

export async function submit(text: string, uri: string, asImage: boolean, offered: string, devices: string[]): Promise<Submission> {
  const key = util.generateRandomUUID();
  if (uri === '') {
    return invoke<Submission>('commit', JSON.stringify({
      request_id: key, text: text, device_ids: devices, local_only: devices.length === 0
    }));
  }
  const file = await fs.open(uri, fs.OpenMode.READ_ONLY);
  try {
    const info = await fs.stat(file.fd);
    // File picker and generic shared URIs always stay files. Only an
    // explicit image import or clipboard representation uses the representation path.
    const type = asImage ? (offered || await imageType(file.fd)) : 'application/octet-stream';
    return await invoke<Submission>('commit', JSON.stringify({
      request_id: key, fd: file.fd, size: info.size, name: file.name, mime: type,
      image: asImage, device_ids: devices, local_only: devices.length === 0
    }));
  } finally {
    await fs.close(file);
  }
}

export async function exportPart(host: common.UIAbilityContext, item: Item, part?: Part): Promise<boolean> {
  const options = new picker.DocumentSaveOptions();
  const ext = item.parts[0].mime.split('/').pop() ?? 'bin';
  options.newFileNames = [part?.name?.replace(/[\\/]/g, '_') || 'Unic.' + ext.replace(/[^a-zA-Z0-9]/g, '')];
  const uris = await new picker.DocumentViewPicker(host).save(options);
  if (!uris.length) return false;
  const file = await fs.open(uris[0], fs.OpenMode.WRITE_ONLY);
  try {
    await invoke<void>('saveFile', JSON.stringify({ id: item.id, fd: file.fd, part: part?.id ?? '' }));
    return true;
  } finally {
    await fs.close(file);
  }
}

interface ExportFile { path: string; name: string; mime: string }
interface StagedMedia { directory: string; files: ExportFile[] }

// API 24 batch sharing accepts file URIs only. The binding owns this fresh
// directory and prunes it with the accompanying media on a later export.
async function textFile(directory: string, text: string): Promise<systemShare.SharedRecord> {
  const path = directory + '/Unic.txt';
  const data = util.TextEncoder.create('utf-8').encodeInto(text);
  const file = await fs.open(path, fs.OpenMode.WRITE_ONLY | fs.OpenMode.CREATE);
  try {
    if (await fs.write(file.fd, data.buffer) !== data.byteLength) throw new Error('unavailable');
  } finally {
    await fs.close(file);
  }
  return { utd: 'general.file', uri: fileUri.getUriFromPath(path) };
}

// The binding stages original bytes in its private, expiring export cache.
// A share target may still be reading the URI when the system panel closes.
export async function shareMedia(host: common.UIAbilityContext, text: string, ids: string[],
  active: () => boolean): Promise<string> {
  const records: systemShare.SharedRecord[] = [];
  if (text && !ids.length) records.push({ utd: 'general.plain-text', content: text });
  for (const id of ids) {
    if (!active()) return '';
    const media = await invoke<StagedMedia>('stageShare', id);
    if (!media.files?.length) throw new Error('not_found');
    if (!active()) return '';
    if (text && !records.length) records.push(await textFile(media.directory, text));
    for (const file of media.files) {
      const type = file.mime === 'application/octet-stream' ? 'general.file' :
        uniformTypeDescriptor.getUniformDataTypeByMIMEType(file.mime);
      records.push({ utd: type, uri: fileUri.getUriFromPath(file.path) });
    }
  }
  if (!active()) return '';
  if (!records.length) throw new Error('not_found');
  return showShare(host, records);
}

interface DiagnosticArchive { path: string; mime: string }

export async function shareDiagnostics(host: common.UIAbilityContext, active: () => boolean): Promise<string> {
  const bundle = await bundleManager.getBundleInfoForSelf(bundleManager.BundleFlag.GET_BUNDLE_INFO_DEFAULT);
  if (!active()) return '';
  const archive = await invoke<DiagnosticArchive>('diagnostics', JSON.stringify({
    app_version: bundle.versionName, app_build: String(bundle.versionCode), bundle_id: bundle.name,
    platform: 'harmonyos', os_version: deviceInfo.osFullName
  }));
  if (!active()) return '';
  if (!archive?.path || archive.mime !== 'application/zip') throw new Error('internal');
  const type = uniformTypeDescriptor.getUniformDataTypeByMIMEType(archive.mime);
  return showShare(host, [{ utd: type, uri: fileUri.getUriFromPath(archive.path) }]);
}

async function showShare(host: common.UIAbilityContext, records: systemShare.SharedRecord[]): Promise<string> {
  const data = new systemShare.SharedData(records[0]);
  records.slice(1).forEach((record: systemShare.SharedRecord) => data.addRecord(record));
  // SINGLE treats multiple records as alternatives in the system chooser.
  const mode = records.length > 1 ? systemShare.SelectionMode.BATCH : systemShare.SelectionMode.SINGLE;
  await new systemShare.ShareController(data).show(host, { selectionMode: mode });
  return '';
}

export async function savePhoto(host: common.UIAbilityContext, id: string, active: () => boolean): Promise<string> {
  const media = await invoke<StagedMedia>('stageShare', id);
  const photo = media.files.find((file: ExportFile) => file.mime.startsWith('image/'));
  if (!photo) throw new Error('unsupported');
  if (!active()) return '';
  const config: photoAccessHelper.PhotoCreationConfig = {
    fileNameExtension: photo.name.split('.').pop() ?? 'png', photoType: photoAccessHelper.PhotoType.IMAGE
  };
  const uris = await photoAccessHelper.getPhotoAccessHelper(host)
    .showAssetsCreationDialog([fileUri.getUriFromPath(photo.path)], [config]);
  if (!uris.length) return '';
  const target = await fs.open(uris[0], fs.OpenMode.WRITE_ONLY);
  try {
    await fs.copyFile(photo.path, target.fd);
    return '已保存到相册';
  } finally {
    await fs.close(target);
  }
}
