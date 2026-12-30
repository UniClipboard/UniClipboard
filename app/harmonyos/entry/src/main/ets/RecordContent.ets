import { url } from '@kit.ArkTS';
import { Folder, FolderEntry, Item, Part } from './Engine';
import { CardPreview, titleOf } from './Cards';
import { blue, bytes, card, DividerRow, Glyph, green, ink, line, soft, subtle } from './Components';
import { getDomainGradient, getDomainInitial } from './shared/domainColor';

export function webDomain(text: string): string {
  const value = text.trim();
  if (!/^https?:\/\//i.test(value) || /[\s\\]/.test(value)) return '';
  try {
    const parsed = url.URL.parseURL(value);
    if (parsed.username || parsed.password) return '';
    return parsed.hostname;
  } catch {
    return '';
  }
}

export function recordKind(item: Item, content: CardPreview): string {
  if (item.kind === 'text') return !content.truncated && webDomain(content.text) ? '链接' : '文本';
  if (item.kind === 'image') return '图片';
  return item.kind.startsWith('directory') || content.files.length > 1 ? '归档' : '文件';
}

export function localMedia(item: Item): boolean {
  return item.parts.some((part: Part) => part.available === true);
}

export function stats(text: string): string {
  let count = 0;
  let lines = 1;
  for (const ch of text) {
    count++;
    if (ch === '\n') lines++;
  }
  return count + ' 字符  ·  ' + lines + ' 行';
}

export function fileFormat(name: string): string {
  return name.includes('.') ? name.substring(name.lastIndexOf('.') + 1).toUpperCase() : '—';
}

@Builder
export function KindBadge(kind: string) {
  Row({ space: 4 }) {
    if (kind === '文本') { Glyph($r('app.media.ic_type'), 14, blue) }
    else if (kind === '链接') { Glyph($r('app.media.ic_link'), 14, '#1BA6D9') }
    else if (kind === '图片') { Glyph($r('app.media.ic_image'), 14, '#21BD5A') }
    else if (kind === '文件') { Glyph($r('app.media.ic_file'), 14, '#FF9500') }
    else { Glyph($r('app.media.ic_layers'), 14, '#AD53DF') }
    Text(kind).fontSize(12).fontColor(ink).maxLines(1).maxFontScale(1.3)
  }.padding({ left: 9, right: 9, top: 6, bottom: 6 }).borderRadius(18).backgroundColor('#15777780')
}

@Component
export struct RecordContent {
  @Prop item: Item;
  @Prop content: CardPreview;
  @Prop folder: Folder;
  @Prop preview: boolean;
  @Prop limit: number;
  @Prop summary: string;
  @Prop domain: string;
  @State dimensions: string = '—';
  @State ratio: number = 1;
  @State imageError: boolean = false;
  openLink: () => void = () => {};
  selectController: TextController = new TextController();
  onTextLayout: () => void = () => {};

  private name(): string { return titleOf(this.item, '', this.content.files); }
  private format(): string {
    return (this.item.parts[0]?.mime ?? this.content.files[0]?.mime ?? '').split('/').pop()?.toUpperCase() || fileFormat(this.name());
  }
  private status(): string { return localMedia(this.item) ? '已下载到本机' : '本机不可用'; }

  @Builder
  private textBody() {
    Column({ space: 9 }) {
      Text(this.content.text, { controller: this.selectController }).id('record-text').onAreaChange(() => this.onTextLayout())
        .fontColor(ink).fontSize(this.preview ? 16 : 18).lineHeight(this.preview ? 23 : 27)
        .copyOption(this.preview ? CopyOptions.None : CopyOptions.InApp)
        .width('100%').padding(16).backgroundColor(card).borderRadius(20)
      if (!this.preview) {
        Text(this.summary).fontSize(13).fontColor(subtle).margin({ left: 14 })
      }
      if (this.content.truncated) {
        Text('内容过长，仅显示部分文本').fontSize(13).fontColor(subtle).margin({ left: 14 })
      }
    }.alignItems(HorizontalAlign.Start).width('100%')
  }

  @Builder
  private linkBody() {
    Column({ space: 12 }) {
      Column() {
        Column() {
          Text(this.domain).fontColor(Color.White).fontSize(21).fontWeight(FontWeight.Bold)
            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
        }.width('100%').height(this.preview ? 128 : 168).padding(16).alignItems(HorizontalAlign.Start)
          .justifyContent(FlexAlign.End).backgroundColor(getDomainGradient(this.domain).start)
        Row({ space: 8 }) {
          Text(getDomainInitial(this.domain)).width(28).height(28).fontColor(Color.White).fontSize(14)
            .textAlign(TextAlign.Center).borderRadius(7).backgroundColor(getDomainGradient(this.domain).end)
          Text(this.domain).fontSize(14).fontColor(ink).fontWeight(FontWeight.Medium).maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
          if (!this.preview) {
            Button({ type: ButtonType.Capsule }) {
              Row({ space: 4 }) {
                Glyph($r('app.media.ic_arrow_up_right'), 15, ink)
                Text('在浏览器中打开').maxFontScale(1.2).fontSize(13).fontColor(ink)
              }
            }.height(36).backgroundColor(soft).padding({ left: 10, right: 10 }).id('detail-browser').onClick(this.openLink)
          }
        }.width('100%').padding(14)
      }.width('100%').backgroundColor(card).borderRadius(this.preview ? 0 : 20).clip(true)
      if (!this.preview) {
        Column({ space: 6 }) {
          Text('完整链接').fontSize(13).fontColor(subtle)
          Text(this.content.text.trim(), { controller: this.selectController }).id('record-url').onAreaChange(() => this.onTextLayout()).fontSize(14).fontColor(ink).fontFamily('monospace')
            .copyOption(CopyOptions.InApp)
        }.width('100%').alignItems(HorizontalAlign.Start).padding(16).borderRadius(20).backgroundColor(card)
      }
    }.width('100%')
  }

  @Builder
  private statistic(label: string, value: string) {
    Column({ space: 4 }) {
      Text(label).fontSize(12).fontColor(subtle)
      Text(label === '尺寸' ? this.dimensions : value).fontSize(14).fontWeight(FontWeight.Medium).fontColor(ink)
        .maxLines(1).minFontSize(10).maxFontSize(14).textOverflow({ overflow: TextOverflow.Ellipsis })
    }.alignItems(HorizontalAlign.Start).layoutWeight(1)
  }

  @Builder
  private photo() {
    Column({ space: 12 }) {
      if (!this.imageError && this.content.thumbnail) {
        Image(this.content.thumbnail).width('100%').aspectRatio(this.ratio)
          .constraintSize({ maxHeight: this.limit }).objectFit(ImageFit.Contain)
          .backgroundColor(card).borderRadius(this.preview ? 0 : 20).draggable(false)
          .id('record-image').accessibilityText(this.name())
          .onComplete((event) => {
            if (!event || event.width <= 0 || event.height <= 0) return;
            this.dimensions = Math.round(event.width) + ' × ' + Math.round(event.height);
            this.ratio = event.width / event.height;
          }).onError(() => { this.imageError = true; })
      } else {
        Text('图片暂时无法显示').fontColor(subtle).height(120).fontSize(15)
      }
      if (!this.preview) {
        Row({ space: 6 }) {
          this.statistic('尺寸', this.dimensions)
          this.statistic('格式', this.format())
          this.statistic('大小', bytes(this.item.total_bytes))
        }.width('100%').padding(12).backgroundColor(card).borderRadius(18)
      }
    }.width('100%')
  }

  @Builder
  private info(label: string, value: string) {
    Row({ space: 12 }) {
      Text(label).fontColor(subtle).fontSize(15)
      Text(value).fontColor(ink).fontSize(15).layoutWeight(1).textAlign(TextAlign.End)
        .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).copyOption(CopyOptions.InApp)
    }.padding({ left: 16, right: 16, top: 11, bottom: 11 }).width('100%')
  }

  @Builder
  private document() {
    Column({ space: 12 }) {
      Column({ space: 10 }) {
        Stack() {
          if (this.item.kind.startsWith('directory') || this.content.files.length > 1) {
            Glyph($r('app.media.ic_layers'), 32, '#AE51DC')
          } else {
            Text(fileFormat(this.name())).fontColor(Color.White).fontWeight(FontWeight.Bold).fontSize(15)
              .padding({ top: 5, bottom: 5, left: 8, right: 8 }).maxLines(1).backgroundColor('#E93445').borderRadius(7)
          }
        }.width(70).height(this.preview ? 70 : 86).borderRadius(10).backgroundColor(card)
          .shadow({ radius: 10, color: '#20000000', offsetY: 3 }).border({ color: line, width: 0.6 })
        Text(this.name()).id('record-filename').fontSize(20).fontWeight(FontWeight.Bold).maxLines(3)
          .textAlign(TextAlign.Center).fontColor(ink).textOverflow({ overflow: TextOverflow.Ellipsis })
        if (this.preview) {
          Text(this.status() + ' · ' + bytes(this.item.total_bytes)).fontSize(13)
            .fontColor(localMedia(this.item) ? green : subtle).padding(7).borderRadius(16).backgroundColor('#1621BD5A')
        } else {
          Text(bytes(this.item.total_bytes)).fontSize(15).fontColor(subtle)
        }
      }.width('100%').padding(20).backgroundColor(card).borderRadius(20)
      if (!this.preview) {
        Column() {
          this.info('文件名', this.name())
          DividerRow(14)
          this.info('类型', this.content.files.length > 1 ? '归档' : fileFormat(this.name()))
          DividerRow(14)
          this.info('本地状态', this.status())
          DividerRow(14)
          this.info('时间', new Date(this.item.last_seen_at_ms).toLocaleString('zh-CN', { hour12: false }))
        }.borderRadius(20).backgroundColor(card)
      }
    }.width('100%')
  }

  @Builder
  private entries() {
    Column({ space: 12 }) {
      Text('目录内容').fontSize(17).fontWeight(FontWeight.Medium).fontColor(ink).id('record-directory')
      if (!this.folder.entries.length) { Text('空目录').fontSize(14).fontColor(subtle) }
      ForEach(this.folder.entries, (entry: FolderEntry) => {
        Row({ space: 10 }) {
          Text(entry.path + (entry.directory && !entry.path.endsWith('/') ? '/' : '')).fontSize(14).fontColor(ink)
            .layoutWeight(1).maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
          if (!entry.directory) { Text(bytes(entry.size)).fontSize(13).fontColor(subtle) }
        }.width('100%')
      }, (entry: FolderEntry) => entry.path)
      if (this.folder.truncated) { Text('仅显示前 200 项').fontSize(13).fontColor(subtle) }
    }.width('100%').alignItems(HorizontalAlign.Start).padding(14)
  }

  build() {
    Column() {
      if (this.item.kind === 'text' && this.domain) { this.linkBody() }
      else if (this.item.kind === 'text') { this.textBody() }
      else if (this.item.kind === 'image') { this.photo() }
      else if (this.item.kind.startsWith('directory') && !this.preview) { this.entries() }
      else { this.document() }
    }.width('100%')
  }
}
