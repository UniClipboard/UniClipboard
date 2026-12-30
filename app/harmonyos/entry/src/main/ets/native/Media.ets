import { common } from '@kit.AbilityKit';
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
  const file = await fs.open(uris[0], fs.OpenMode.WRITE_ONLY | fs.OpenMode.TRUNC);
  try {
    await invoke<void>('saveFile', JSON.stringify({ id: item.id, fd: file.fd, part: part?.id ?? '' }));
    return true;
  } finally {
    await fs.close(file);
  }
}

interface ExportFile { path: string; name: string; mime: string }
interface StagedMedia { files: ExportFile[] }

// The binding stages original bytes in its private, expiring export cache.
// A share target may still be reading the URI when the system panel closes.
export async function shareMedia(host: common.UIAbilityContext, id: string, active: () => boolean): Promise<string> {
  const media = await invoke<StagedMedia>('stageShare', id);
  if (!active()) return '';
  const records = media.files.map((file: ExportFile): systemShare.SharedRecord => {
    return { utd: uniformTypeDescriptor.getUniformDataTypeByMIMEType(file.mime),
      uri: fileUri.getUriFromPath(file.path) };
  });
  if (!records.length) throw new Error('not_found');
  const data = new systemShare.SharedData(records[0]);
  records.slice(1).forEach((record: systemShare.SharedRecord) => data.addRecord(record));
  await new systemShare.ShareController(data).show(host, {});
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
