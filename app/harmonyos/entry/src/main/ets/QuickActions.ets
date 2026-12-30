import { blue, card, DividerRow, Explanation, Glyph, green, ink, SectionTitle, soft, subtle } from './Components';

interface Group { key: string; title: string; actions: Action[] }
interface Choice { key: string; visible: boolean }
type Profile = Record<string, Choice[]>;

export interface Action { key: string; name: string; icon: Resource }
export const select: Action = { key: 'select', name: '选择', icon: $r('app.media.ic_circle_check') };
export const plain: Action = { key: 'plain', name: '复制为纯文本', icon: $r('app.media.ic_copy') };
export const words: Action = { key: 'words', name: '选择文本', icon: $r('app.media.ic_text_cursor') };
export const browser: Action = { key: 'browser', name: '在浏览器中打开', icon: $r('app.media.ic_globe') };
export const share: Action = { key: 'share', name: '分享', icon: $r('app.media.ic_share') };
export const photo: Action = { key: 'photo', name: '保存到相册', icon: $r('app.media.ic_download') };
export const save: Action = { key: 'save', name: '保存文件', icon: $r('app.media.ic_folder_open') };
export const edit: Action = { key: 'tags', name: '编辑标签', icon: $r('app.media.ic_tags') };
export interface QuickAction extends Action {
  color: ResourceColor;
  tint: string;
}

export const addActions: QuickAction[] = [
  { key: 'sync', name: '立即同步', icon: $r('app.media.ic_refresh_cw'), color: ink, tint: '#1F888890' },
  { key: 'camera', name: '拍照', icon: $r('app.media.ic_camera'), color: '#009EC8', tint: '#2031B9FF' },
  { key: 'photo', name: '相册', icon: $r('app.media.ic_image'), color: '#13B958', tint: '#2021CA5B' },
  { key: 'file', name: '选择文件', icon: $r('app.media.ic_file_text'), color: '#FF9500', tint: '#20FF9500' },
  { key: 'clipboard', name: '上传剪贴板', icon: $r('app.media.ic_clipboard'), color: blue, tint: '#20007AFF' }
];

export const send: Action = { key: 'send', name: '发送到', icon: $r('app.media.ic_send') };
export const pickerActions: Action[] = [
  { key: 'search', name: '网页搜索', icon: $r('app.media.ic_globe') }, share, send,
  { key: 'copy', name: '复制', icon: $r('app.media.ic_copy') }
];

const groups: Group[] = [
  { key: 'add', title: '首页添加菜单', actions: addActions },
  { key: 'preview', title: '长按预览', actions: [
    browser, words, photo, save, select, plain, share,
    { key: 'pin', name: '置顶', icon: $r('app.media.ic_pin') }, edit
  ] },
  { key: 'detail', title: '记录详情', actions: [words, photo, save, send, share] },
  { key: 'picker', title: '分词与编辑', actions: pickerActions }
];

function profileFor(saved: string): Profile {
  try { return JSON.parse(saved) as Profile; } catch { return {}; }
}

function choices(saved: string, key: string): Choice[] {
  const group = groups.find((g: Group) => g.key === key)!;
  const stored = profileFor(saved)[key] ?? [];
  const result: Choice[] = [];
  const known = new Set<string>(group.actions.map((item: Action) => item.key));
  for (const row of stored) {
    if (known.delete(row.key)) result.push(row);
  }
  known.forEach((id: string) => result.push({ key: id, visible: true }));
  return result;
}

function shortcutKeys(saved: string, key: string): string[] {
  return choices(saved, key).filter((row: Choice) => row.visible).map((row: Choice) => row.key);
}

export function shortcutsFor<T extends Action>(saved: string, group: string, actions: T[]): T[] {
  const keys = shortcutKeys(saved, group);
  return actions.filter((a: T) => keys.includes(a.key))
    .sort((a: T, b: T) => keys.indexOf(a.key) - keys.indexOf(b.key));
}

@Component
export struct ActionEditor {
  @StorageLink('quickActions') saved: string = '{}';

  private change(group: Group, choice: Choice, offset: number): void {
    const items = choices(this.saved, group.key);
    const from = items.findIndex((row: Choice) => row.key === choice.key);
    const to = from + offset;
    if (from < 0 || to < 0 || to >= items.length) return;
    if (offset === 0) {
      if (choice.visible && items.filter((item: Choice) => item.visible).length === 1 &&
        (group.key === 'add' || group.key === 'picker')) return;
      items[from].visible = !choice.visible;
    } else {
      const moved = items.splice(from, 1)[0];
      items.splice(to, 0, moved);
    }
    const profile = profileFor(this.saved);
    profile[group.key] = items;
    this.saved = JSON.stringify(profile);
  }

  @Builder
  private item(group: Group, choice: Choice, shortcut: Action, index: number) {
    Row({ space: 6 }) {
      Glyph(shortcut.icon, 18, choice.visible ? ink : subtle)
      Text(shortcut.name).fontSize(15).fontColor(choice.visible ? ink : subtle).layoutWeight(1)
        .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
      Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_arrow_up'), 18, ink) }
        .backgroundColor(soft).width(34).height(34).enabled(index > 0).accessibilityText('上移' + shortcut.name)
        .id('up-' + group.key + '-' + choice.key).onClick(() => this.change(group, choice, -1))
      Button({ type: ButtonType.Circle }) { Glyph($r('app.media.ic_arrow_down'), 18, ink) }
        .backgroundColor(soft).width(34).height(34).enabled(index < group.actions.length - 1)
        .accessibilityText('下移' + shortcut.name).id('down-' + group.key + '-' + choice.key)
        .onClick(() => this.change(group, choice, 1))
      Toggle({ type: ToggleType.Switch, isOn: choice.visible }).selectedColor(green)
        .accessibilityText('显示' + shortcut.name).id('visible-' + group.key + '-' + choice.key)
        .enabled(!choice.visible || (group.key !== 'add' && group.key !== 'picker') || shortcutKeys(this.saved, group.key).length > 1)
        .onChange((value: boolean) => { if (value !== choice.visible) this.change(group, choice, 0); })
    }.constraintSize({ minHeight: 56 }).width('100%').padding({ left: 15, right: 12, top: 6, bottom: 6 })
  }

  build() {
    Column() {
      Explanation('用箭头调整顺序，用开关选择显示的操作。仅在本机生效。')
      ForEach(groups, (group: Group) => {
        SectionTitle(group.title)
        Column() {
          ForEach(choices(this.saved, group.key), (choice: Choice, i: number) => {
            if (i) { DividerRow(42) }
            this.item(group, choice, group.actions.find((item: Action) => item.key === choice.key)!, i)
          }, (choice: Choice, i: number) => choice.key + '-' + i + '-' + choice.visible)
        }.width('100%').backgroundColor(card).borderRadius(20)
      }, (group: Group) => group.key)
      Button('恢复默认操作').width('100%').height(48).fontColor(blue).backgroundColor(card)
        .margin({ top: 20 }).id('actions-reset').onClick(() => { this.saved = '{}'; })
    }.width('100%')
  }
}
