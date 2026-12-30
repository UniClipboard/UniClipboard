import { common } from '@kit.AbilityKit';
import { fileIo as fs, picker } from '@kit.CoreFileKit';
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
