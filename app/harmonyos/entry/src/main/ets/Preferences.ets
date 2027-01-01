import { ConfigurationConstant } from '@kit.AbilityKit';
import { Snapshot, Preferences, Device, online, pending } from './Engine';
import { runtime } from './Provider';
import { SupportReports } from './SupportReports';
import { ActionEditor } from './QuickActions';
import { bg, card, line, warning, Arrow, blue, bytes, DividerRow, Explanation, Glyph, green, ink, Primary, red,
  SectionTitle, soft, subtle, Tile } from './Components';

interface Option { name: string; value: number }
const mib = 1024 * 1024;
const gib = 1024 * mib;
const themes: string[] = ['跟随系统', '浅色', '深色'];
const modes: ConfigurationConstant.ColorMode[] = [ConfigurationConstant.ColorMode.COLOR_MODE_NOT_SET,
  ConfigurationConstant.ColorMode.COLOR_MODE_LIGHT, ConfigurationConstant.ColorMode.COLOR_MODE_DARK];

export function applyAppearance(context: UIContext, theme: number): boolean {
  try {
    const host = context.getHostContext();
    if (!host) return false;
    host.getApplicationContext().setColorMode(modes[theme] ?? modes[0]);
    return true;
  } catch { return false; }
}

function sizeLabel(value: number): string {
  if (!value) return '0 B';
  return value >= gib ? (value / gib) + ' GiB' : (value / mib) + ' MiB';
}

function sizes(values: number[], unit: number): Option[] {
  return values.map((n: number): Option => { return { name: sizeLabel(n * unit), value: n * unit }; });
}

function limits(values: number[], unit: string): Option[] {
  return values.map((n: number): Option => { return { name: n ? n + unit : '不限', value: n }; });
}

@Builder
function Info(name: string, value: string, color: ResourceColor) {
  Row({ space: 12 }) {
    Text(name).fontColor(ink).fontSize(16).layoutWeight(1)
    Text(value).fontColor(color).fontSize(15).maxLines(2).constraintSize({ maxWidth: '62%' }).textOverflow({ overflow: TextOverflow.Ellipsis })
  }.width('100%').constraintSize({ minHeight: 50 }).padding({ left: 16, right: 16, top: 10, bottom: 10 })
}

@Component
export struct PreferencesPage {
  @Prop @Watch('refresh') state: Snapshot;
  @Prop @Watch('routeChanged') section: string;
  @Prop busy: boolean;
  @Prop granted: boolean;
  @StorageLink('appTheme') theme: number = 0;
  page: (section: string) => void = () => {};
  change: (modify: (settings: Preferences) => void) => void = () => {};
  compose: () => void = () => {};
  shareDiagnostics: () => void = () => {};
  clear: () => void = () => {};
  move: (y: number) => void = () => {};
  back: () => void = () => {};
  @State private usage: number = -1;
  @State private tags: string[] = [];
  @State private shift: number = 0;
  private scroll = new Scroller();
  private epoch: number = 0;
  private returning: boolean = false;
  private lastRevision: string = '';

  aboutToAppear(): void { this.routeChanged(); }
  aboutToDisappear(): void { this.epoch++; }
  private routeChanged(): void {
    this.epoch++;
    this.shift = 0;
    this.lastRevision = '';
    this.refresh();
  }

  private async refresh(): Promise<void> {
    const revision = this.state.history_revision + '/' + this.state.settings.revision;
    if (revision === this.lastRevision) return;
    this.lastRevision = revision;
    const epoch = ++this.epoch;
    try {
      if (this.section === 'storage') {
        const value = await runtime.cacheUsage();
        if (epoch === this.epoch) this.usage = value.stored_bytes + value.reserved_bytes;
      } else if (this.section === 'history') {
        const names = await runtime.historyTags();
        if (epoch !== this.epoch) return;
        const excluded = this.state.settings.value.history?.excluded_tags ?? [];
        this.tags = Array.from(new Set<string>(names.concat(excluded)))
          .filter((tag: string) => !['pinned', 'favorite'].includes(tag));
      }
    } catch {
      if (epoch === this.epoch) this.usage = -1;
    }
  }

  @Builder
  private row(label: string, icon: Resource, color: ResourceColor, target: string, detail: string = '',
    action?: () => void) {
    Row({ space: 12 }) {
      Tile(icon, color, 29, true)
      Text(label).layoutWeight(1).fontSize(16).fontColor(ink).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
      if (detail) {
        Text(detail).fontColor(subtle).fontSize(14).constraintSize({ maxWidth: '44%' })
          .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      Arrow()
    }.width('100%').constraintSize({ minHeight: 52 }).padding({ left: 15, right: 12, top: 10, bottom: 10 }).id('settings-' + target)
      .clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityRole(AccessibilityRoleType.BUTTON)
      .enabled(!action || !this.busy).onClick(() => {
        if (action) action();
        else this.page(target);
      })
  }

  @Builder
  private control(id: string, label: string, value: boolean, change: (value: boolean) => void) {
    Row({ space: 14 }) {
      Text(label).fontColor(ink).fontSize(16).layoutWeight(1)
      Toggle({ type: ToggleType.Switch, isOn: value }).selectedColor(green).enabled(!this.busy)
        .id(id).accessibilityText(label).onChange((next: boolean) => { if (value !== next) change(next); })
    }.width('100%').constraintSize({ minHeight: 52 }).padding({ left: 16, right: 15, top: 9, bottom: 9 })
  }

  @Builder
  private choices(id: string, label: string, current: number, options: Option[], change: (value: number) => void) {
    Row({ space: 10 }) {
      Text(label).fontSize(16).fontColor(ink).layoutWeight(1)
      Text(options.find((item: Option) => item.value === current)?.name ?? this.formatLimit(id, current))
        .fontColor(subtle).fontSize(15).maxLines(1).maxFontScale(1.3)
      Glyph($r('app.media.ic_chevrons_up_down'), 17, subtle)
    }.width('100%').constraintSize({ minHeight: 52 }).padding({ left: 16, right: 15, top: 10, bottom: 10 })
      .id(id).accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.BUTTON).enabled(!this.busy)
      .clickEffect({ level: ClickEffectLevel.LIGHT })
      .bindMenu(this.optionMenu(id, current, options, change), { placement: Placement.BottomRight })
  }

  private formatLimit(id: string, current: number): string {
    if (id === 'retention-days') return current + ' 天';
    if (id === 'history-max-items') return current + ' 条';
    return sizeLabel(current);
  }

  @Builder
  private optionMenu(id: string, current: number, options: Option[], change: (value: number) => void) {
    Menu() {
      ForEach(options, (item: Option) => {
        MenuItem({ content: item.name }).selected(item.value === current).selectIcon(true)
          .id(id + '-' + item.value).onClick(() => { if (!this.busy && current !== item.value) change(item.value); })
      }, (item: Option) => item.value.toString())
    }.width(200)
  }

  @Builder
  private appearanceMenu() {
    Menu() {
      ForEach(themes, (name: string, i: number) => {
        MenuItem({ content: name }).selected(this.theme === i).selectIcon(true).id('theme-' + i)
          .onClick(() => { if (applyAppearance(this.getUIContext(), i)) this.theme = i; })
      }, (name: string) => name)
    }.width(192)
  }

  @Builder
  private main() {
    SectionTitle('云服务')
    Column() {
      this.row(this.state.cloud?.status.email || '云账号', $r('app.media.ic_cloud'), '#007AFF', 'account')
    }.borderRadius(22).backgroundColor(card)
    Explanation('本地历史与设备直连无需登录。')
    SectionTitle('剪贴板同步')
    Column() {
      Row({ space: 12 }) {
        Tile($r('app.media.ic_refresh_cw'), '#28BE5A', 29, true)
        Column({ space: 2 }) {
          Text('设备同步').fontColor(ink).fontSize(16)
          Text(this.state.settings.value.sync.enabled ? '同步已开启' : '同步已暂停')
            .fontColor(subtle).fontSize(12)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        Toggle({ type: ToggleType.Switch, isOn: this.state.settings.value.sync.enabled })
          .id('sync-switch').enabled(!this.busy).selectedColor(green).accessibilityText('设备同步')
          .onChange((value: boolean) => {
            if (this.state.settings.value.sync.enabled !== value) this.change((s: Preferences) => { s.sync.enabled = value; });
          })
      }.width('100%').constraintSize({ minHeight: 62 }).padding({ left: 15, right: 16, top: 9, bottom: 9 })
      DividerRow(55)
      this.row('同步', $r('app.media.ic_arrow_up_down'), '#007AFF', 'sync')
      DividerRow(55)
      this.row('剪贴板访问权限', $r('app.media.ic_clipboard_list'), '#17B5CB', 'clipboard')
    }.borderRadius(22).backgroundColor(card)
    Explanation('使用系统粘贴控件读取剪贴板。关闭同步后仍可保存和搜索本机记录。')
    SectionTitle('通用')
    Column() {
      this.row('历史记录', $r('app.media.ic_clock'), '#007AFF', 'history',
        this.state.settings.value.history?.max_items ? String(this.state.settings.value.history?.max_items) : '不限')
      DividerRow(55)
      this.row('快捷操作', $r('app.media.ic_sliders_horizontal'), '#6D5ADF', 'actions')
      DividerRow(55)
      Row({ space: 12 }) {
        Tile($r('app.media.ic_palette'), '#665CEC', 29, true)
        Text('外观').fontColor(ink).fontSize(16).layoutWeight(1)
        Text(themes[this.theme]).fontColor(subtle).fontSize(14)
        Glyph($r('app.media.ic_chevrons_up_down'), 16, subtle)
      }.padding({ left: 15, right: 12 }).width('100%').height(52).id('settings-appearance')
        .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.BUTTON).clickEffect({ level: ClickEffectLevel.LIGHT })
        .bindMenu(this.appearanceMenu(), { placement: Placement.BottomRight })
      DividerRow(55)
      this.row('存储与缓存', $r('app.media.ic_hard_drive'), '#8E8E93', 'storage')
      DividerRow(55)
      this.row('高级网络', $r('app.media.ic_network'), '#20A6DB', 'network')
    }.borderRadius(22).backgroundColor(card)
    SectionTitle('扩展与权限')
    Column() {
      this.row('系统分享', $r('app.media.ic_share'), '#007AFF', 'share')
    }.borderRadius(22).backgroundColor(card)
    SectionTitle('支持')
    Column() {
      this.row('诊断信息', $r('app.media.ic_bug'), '#FF9500', 'diagnostics')
      DividerRow(55)
      this.row('在电脑使用', $r('app.media.ic_laptop'), '#5856D6', 'desktop')
    }.borderRadius(22).backgroundColor(card)
    SectionTitle('其他')
    Column() {
      this.row('隐私', $r('app.media.ic_shield'), '#007AFF', 'privacy')
      DividerRow(55)
      this.row('关于', $r('app.media.ic_info'), '#8E8E93', 'about')
    }.borderRadius(22).backgroundColor(card)
  }

  @Builder
  private syncPage() {
    Column() {
      this.row('本机名称', $r('app.media.ic_smartphone'), '#5E5CE6', 'name', this.state.settings.value.device_name)
      DividerRow(16)
      this.control('sync-enabled', '启用同步', this.state.settings.value.sync.enabled,
        (value: boolean) => this.change((s: Preferences) => { s.sync.enabled = value; }))
      DividerRow(16)
      this.control('sync-files', '同步文件', this.state.settings.value.sync.files,
        (value: boolean) => this.change((s: Preferences) => { s.sync.files = value; }))
      DividerRow(16)
      this.control('sync-restore', '同步恢复的历史内容', !!this.state.settings.value.sync.on_restore,
        (value: boolean) => this.change((s: Preferences) => { s.sync.on_restore = value; }))
      DividerRow(16)
      this.control('sync-introductions', '推荐设备', !!this.state.settings.value.sync.introductions,
        (value: boolean) => this.change((s: Preferences) => { s.sync.introductions = value; }))
    }.width('100%').backgroundColor(card).borderRadius(21)
    Explanation('推荐设备仍须配对和核对指纹。手动保存的内容仅留在本机，使用“发送到”选择接收设备。')
  }

  private exclude(tag: string, value: boolean): void {
    this.change((s: Preferences) => {
      if (!s.history) return;
      const next = new Set<string>(s.history.excluded_tags ?? []);
      if (value) next.add(tag);
      else next.delete(tag);
      s.history.excluded_tags = Array.from(next);
    });
  }

  @Builder
  private excludeRow(tag: string, label: string, id: string) {
    this.control(id, label, !!this.state.settings.value.history?.excluded_tags?.includes(tag),
      (value: boolean) => this.exclude(tag, value))
  }

  @Builder
  private historyPage() {
    Column() {
      this.control('history-cleanup', '自动清理', !!this.state.settings.value.history?.auto_cleanup,
        (value: boolean) => this.change((s: Preferences) => { if (s.history) s.history.auto_cleanup = value; }))
      DividerRow(16)
      this.choices('retention-days', '保留天数', this.state.settings.value.history?.retention_days ?? 0,
        limits([0, 7, 30, 90, 180, 365], ' 天'), (value: number) => this.change((s: Preferences) => {
          if (s.history) s.history.retention_days = value;
        }))
      DividerRow(16)
      this.choices('history-max-items', '记录上限', this.state.settings.value.history?.max_items ?? 0,
        limits([0, 100, 200, 500, 1000, 2000, 5000, 10000], ' 条'), (value: number) => this.change((s: Preferences) => {
          if (s.history) s.history.max_items = value;
        }))
    }.width('100%').backgroundColor(card).borderRadius(21)
    Explanation('缩短保留时间或降低上限可能清除旧记录。选择“不限”可取消对应限制。')
    SectionTitle('自动清理时保留')
    Column() {
      this.excludeRow('favorite', '收藏', 'exclude-favorite')
      DividerRow(16)
      this.excludeRow('pinned', '置顶', 'exclude-pinned')
      ForEach(this.tags, (name: string, index: number) => {
        DividerRow(16)
        this.excludeRow(name, name, 'exclude-custom-' + index)
      }, (name: string) => name)
    }.width('100%').backgroundColor(card).borderRadius(21)
    Explanation('带有以上已开启标签的记录不会被自动清理。')
  }

  @Builder
  private storage() {
    SectionTitle('存储空间')
    Column() {
      this.choices('storage-limit', '存储上限', this.state.settings.value.storage?.max_bytes ?? 0,
        sizes([1, 2, 4, 8], gib), (value: number) => this.change((s: Preferences) => {
          if (s.storage) s.storage.max_bytes = value;
        }))
      DividerRow(16)
      Info('文件占用', this.usage < 0 ? '—' : bytes(this.usage), subtle)
      DividerRow(16)
      Button('清除预览缓存').height(48).fontSize(16).width('100%').backgroundColor(card).fontColor(red)
        .id('clear-previews').enabled(!this.busy).onClick(this.clear)
    }.backgroundColor(card).borderRadius(22)
    Explanation('清除缓存不会删除历史记录和原文件。再次查看图片时会重新生成预览。')
    Column() {
      this.choices('network-file-limit', '跨网络文件上限', this.state.settings.value.sync.cross_network_file_max_bytes ?? 0,
        sizes([0, 10, 25, 50, 100], mib), (value: number) => this.change((s: Preferences) => {
          s.sync.cross_network_file_max_bytes = value;
        }))
    }.backgroundColor(card).borderRadius(22).margin({ top: 20 })
    Explanation('设为 0 时不跨网络发送文件。超过上限的文件可用局域网直连传输。')
    SectionTitle('历史记录')
    Column() {
      this.row('保留策略', $r('app.media.ic_clock'), '#FF9500', 'history',
        this.state.settings.value.history?.retention_days ? this.state.settings.value.history?.retention_days + ' 天' : '不限')
    }.backgroundColor(card).borderRadius(22)
  }

  @Builder
  private clipboard() {
    Column({ space: 14 }) {
      Row({ space: 10 }) {
        Tile($r('app.media.ic_clipboard_list'), '#007AFF', 29, true)
        Text('使用系统粘贴控件').layoutWeight(1).fontSize(17).fontWeight(FontWeight.Bold).fontColor(ink)
      }.width('100%')
      Text('打开“添加内容”，点按系统粘贴按钮，临时授权 Unic 读取剪贴板。退到后台后需要重新授权。')
        .fontColor(subtle).fontSize(14).lineHeight(21)
      Primary('前往剪贴板', this.compose, !this.busy)
    }.width('100%').padding(16).backgroundColor(card).borderRadius(22)
    SectionTitle('当前权限')
    Column() {
      Info('读取剪贴板', this.granted && this.state.capabilities?.effective.observe !== 'permission_required' ?
        '可用' : '需要权限', this.granted ? green : warning)
      DividerRow(16)
      Info('写入剪贴板', this.state.capabilities?.effective.apply === 'unavailable' ? '不可用' : '可用', green)
      DividerRow(16)
      Info('自动监听', '未开启', subtle)
    }.backgroundColor(card).borderRadius(22)
    Explanation('手动复制成功后，若系统未授权回读，Unic 会提示未核验写入结果。')
  }

  @Builder
  private network() {
    Column() {
      Info('运行状态', this.state.runtime === 'active' ? '前台运行' : '已暂停', subtle)
      DividerRow(16)
      Info('已连接设备', String((this.state.devices ?? []).filter((peer: Device) => online(peer)).length), subtle)
    }.backgroundColor(card).borderRadius(22)
    SectionTitle('传输方式')
    Column() {
      if (this.state.settings.value.sync.lan_direct) {
        this.control('network-lan', '局域网直连', !!this.state.settings.value.sync.lan_direct?.enabled,
          (value: boolean) => this.change((s: Preferences) => { if (s.sync.lan_direct) s.sync.lan_direct.enabled = value; }))
        DividerRow(16)
      }
      if (this.state.settings.value.sync.relay) {
        this.control('network-relay', '启用混合中转', !!this.state.settings.value.sync.relay?.enabled,
          (value: boolean) => this.change((s: Preferences) => { if (s.sync.relay) s.sync.relay.enabled = value; }))
        DividerRow(16)
        this.choices('relay-limit', '单次中转上限', this.state.settings.value.sync.relay?.max_bytes || 25 * mib,
          sizes([1, 10, 25, 50, 100], mib), (value: number) => this.change((s: Preferences) => {
            if (s.sync.relay) s.sync.relay.max_bytes = value;
          }))
      }
    }.backgroundColor(card).borderRadius(22)
    Explanation('设备直连不消耗中转额度。中转可用性取决于当前账号和服务配置。')
  }

  @Builder
  private account() {
    SectionTitle('当前账号')
    Column() {
      if (this.state.cloud?.status.signed_in) {
        Info('邮箱', this.state.cloud?.status.email ?? '', subtle)
        DividerRow(16)
        Info('订阅方案', this.state.cloud?.usage.tier.toUpperCase() ?? '', blue)
        DividerRow(16)
      }
      Info('状态', this.state.cloud?.status.signed_in ? '已登录' : '未登录', this.state.cloud?.status.signed_in ? green : subtle)
      DividerRow(16)
      Info('当前设备', this.state.settings.value.device_name, subtle)
    }.backgroundColor(card).borderRadius(22)
    if (this.state.cloud?.status.signed_in) {
      SectionTitle('云中转用量')
      Column({ space: 12 }) {
        Row() {
          Text(bytes(this.state.cloud?.usage.used_bytes ?? 0) + ' 已用').fontColor(ink).fontWeight(FontWeight.Medium).fontSize(17)
          Blank()
          Text('共 ' + bytes(this.state.cloud?.usage.quota_bytes ?? 0)).fontSize(14).fontColor(subtle)
        }.width('100%')
        Progress({ value: this.state.cloud?.usage.used_bytes ?? 0, total: this.state.cloud?.usage.quota_bytes || 1,
          type: ProgressType.Linear }).color(blue).backgroundColor(soft).width('100%')
      }.width('100%').padding(16).borderRadius(22).backgroundColor(card)
      Explanation('单次中转上限为 ' + bytes(this.state.cloud?.usage.max_transfer_bytes ?? 0) + '。局域网直连不占用云中转流量。')
      SectionTitle('账号管理')
      Column() {
        Button('退出登录').fontColor(red).fontSize(16).height(46).backgroundColor(card).width('100%').enabled(false)
        DividerRow(0)
        Button('删除云账号').fontColor(red).fontSize(16).height(46).backgroundColor(card).width('100%').enabled(false)
      }.width('100%').backgroundColor(card).borderRadius(22)
      Explanation('演示账号仅供查看，不执行真实账号操作。')
    } else {
      Explanation('此版本未接入云账号登录。本机历史和设备直连无需登录。')
    }
  }

  @Builder
  private sharing() {
    Column({ space: 14 }) {
      Tile($r('app.media.ic_share'), '#007AFF', 52, true)
      Text('使用系统分享').fontColor(ink).fontSize(19).fontWeight(FontWeight.Bold)
      Text('在其他应用中选择文字、图片或文件，点按“分享”，再选择 Unic。打开收到的内容后，可先检查再保存或发送。')
        .fontColor(subtle).lineHeight(22).fontSize(15)
    }.padding(20).width('100%').borderRadius(22).backgroundColor(card)
    SectionTitle('从 Unic 分享')
    Column({ space: 12 }) {
      Text('在记录详情中点按分享按钮，或从历史页选择多条记录。分词页会分享编辑后的文字。')
        .fontSize(15).fontColor(ink).lineHeight(23)
      Button('打开剪贴板').fontColor(blue).backgroundColor(soft).width('100%')
        .onClick(() => this.page('home')).id('share-open-home')
    }.padding(16).width('100%').borderRadius(22).backgroundColor(card)
    Explanation('与图片或文件一起分享时，文字会合并为 Unic.txt。文件夹仅支持发送到配对设备。')
  }

  @Builder
  private diagnostics() {
    Column() {
      Info('运行状态', this.state.runtime === 'active' ? '前台运行' : '已暂停', subtle)
      DividerRow(16)
      Info('设备同步', this.state.settings.value.sync.enabled ? '已开启' : '已暂停', subtle)
      DividerRow(16)
      Info('已配对设备', String((this.state.devices ?? []).filter((d: Device) => d.trust === 'trusted').length), subtle)
      DividerRow(16)
      Info('待核对设备', String((this.state.devices ?? []).filter((d: Device) => !!pending(d).length).length), subtle)
      DividerRow(16)
      Info('历史版本', this.state.history_revision, subtle)
    }.width('100%').backgroundColor(card).borderRadius(21)
    SectionTitle('联系支持')
    Column() {
      this.row('分享诊断报告', $r('app.media.ic_bug'), '#FF9500', 'reports', '获取编号')
      DividerRow(55)
      this.row(this.busy ? '正在准备诊断包…' : '分享诊断包', $r('app.media.ic_share'), '#007AFF',
        'diagnostic-zip', 'ZIP 文件', this.shareDiagnostics)
    }.borderRadius(21).backgroundColor(card)
    Explanation('请仅将诊断包分享给可信任的人。')
  }

  @Builder
  private infoPage(route: string) {
    Column({ space: 14 }) {
      Image($r('app.media.unic_mark')).width(72).height(72).borderRadius(17)
      Text(route === 'desktop' ? '在电脑使用 Unic' : 'Unic').fontSize(22).fontColor(ink).fontWeight(FontWeight.Bold)
      if (route === 'privacy') {
        Text('仅在你操作时读取剪贴板。设备配对须双方批准。分词和历史搜索在本机执行。')
          .fontColor(subtle).fontSize(15).lineHeight(22)
        Text('网页搜索会把选中文字交给浏览器。共享文件时，所选应用可读取你分享的副本。')
          .fontColor(subtle).fontSize(15).lineHeight(22)
      } else if (route === 'desktop') {
        Text('在电脑上安装并打开 Unic，选择添加设备。在手机设备页扫码或输入配对码，随后在两端核对指纹。')
          .fontColor(subtle).fontSize(15).lineHeight(22)
        Primary('前往设备', () => this.page('devices'), true)
      } else {
        Text('HarmonyOS · 0.1.0').fontSize(15).fontColor(subtle)
        Button('隐私').fontColor(blue).backgroundColor(soft).width('100%').onClick(() => this.page('privacy'))
        Button('诊断信息').fontColor(blue).backgroundColor(soft).width('100%').onClick(() => this.page('diagnostics'))
      }
    }.padding(24).width('100%').backgroundColor(card).borderRadius(22)
  }

  @Builder
  private screen(route: string) {
    if (route === 'sync') { this.syncPage() }
    else if (route === 'clipboard') { this.clipboard() }
    else if (route === 'storage') { this.storage() }
    else if (route === 'account') { this.account() }
    else if (route === 'history') { this.historyPage() }
    else if (route === 'network') { this.network() }
    else if (route === 'actions') { ActionEditor() }
    else if (route === 'share') { this.sharing() }
    else if (route === 'diagnostics') { this.diagnostics() }
    else if (route === 'about' || route === 'privacy' || route === 'desktop') { this.infoPage(route) }
    else { this.main() }
  }

  private resetDrag(): void {
    this.returning = false;
    this.getUIContext().animateTo({ duration: 180, curve: Curve.EaseOut }, () => { this.shift = 0; });
  }

  build() {
    Stack({ alignContent: Alignment.TopStart }) {
      Scroll(this.scroll) {
        Column() { this.main() }.width('100%').padding({ left: 18, right: 18, bottom: 110 })
      }.height('100%').width('100%').align(Alignment.Top).scrollBar(BarState.Off)
        .accessibilityLevel(this.section ? 'no-hide-descendants' : 'auto').enabled(!this.section)
        .onDidScroll(() => this.move(this.scroll.currentOffset().yOffset))
      if (this.section) {
        ForEach([this.section], (route: string) => {
          Scroll() {
            Column() {
              if (route === 'reports') {
                SupportReports({ active: this.section === 'reports', granted: this.granted })
              } else {
                ForEach([this.state.settings.revision], (revision: string) => { this.screen(route) },
                  (revision: string) => revision)
              }
            }.width('100%').padding({ left: 18, right: 18, top: 8, bottom: 48 })
          }.height('100%').width('100%').align(Alignment.Top).scrollBar(BarState.Off).id('preferences-' + route)
            .backgroundColor(bg).translate({ x: this.shift })
            .parallelGesture(PanGesture({ direction: PanDirection.Horizontal, distance: 8 })
              .onActionStart((e: GestureEvent) => {
                this.returning = !!e.fingerList.length && e.fingerList[0].localX - e.offsetX < 28 && e.offsetX > 0;
              }).onActionUpdate((e: GestureEvent) => {
                if (this.returning) this.shift = Math.max(0, e.offsetX);
              }).onActionEnd((e: GestureEvent) => {
                if (this.returning && (this.shift > 125 || e.velocityX > 800)) this.back();
                this.resetDrag();
              }).onActionCancel(() => this.resetDrag()))
            .transition(TransitionEffect.move(TransitionEdge.END).animation({ duration: 250, curve: Curve.EaseOut }))
        }, (route: string) => route)
      }
    }.width('100%').layoutWeight(1)
  }
}

@Component
export struct Introduction {
  @Link step: number;
  done: () => void = () => {};
  private finished: boolean = false;

  aboutToDisappear(): void {
    this.finished = true;
  }

  private finish(): void {
    if (this.finished) return;
    this.finished = true;
    this.done();
  }

  @Builder
  private chip(icon: Resource, color: ResourceColor, title: string, subtitle: string, x: number, y: number) {
    Row({ space: 7 }) {
      Tile(icon, color, 25, false)
      Column({ space: 2 }) {
        Text(title).fontSize(12).fontColor(ink).fontWeight(FontWeight.Medium)
        Text(subtitle).fontSize(10).fontColor(subtle)
      }.alignItems(HorizontalAlign.Start)
    }.backgroundColor(card).padding(9).borderRadius(14).shadow({ radius: 18, color: '#13000000', offsetY: 4 })
      .offset({ x: x, y: y })
  }

  @Builder
  private slide(index: number, title: string, subtitle: string) {
    Scroll() {
      Column() {
        Stack() {
          Circle().fill(soft).width(204).height(204)
          if (index > 0) {
            Tile(index === 2 ? $r('app.media.ic_file_down') : $r('app.media.ic_monitor_smartphone'), ink, 78, true)
          } else {
            Image($r('app.media.unic_mark')).width(78).height(78).borderRadius(21).draggable(false)
            this.chip($r('app.media.ic_type'), blue, '会议要点', '文本', -87, -95)
            this.chip($r('app.media.ic_link'), '#29ABE2', 'github.com/unic', '链接', 82, -77)
            this.chip($r('app.media.ic_image'), green, '截图.png', '图片', -86, 88)
            this.chip($r('app.media.ic_file'), '#FF9500', '清单.pdf', '文件', 84, 88)
          }
        }.width('100%').height(252)
        Text(title).fontSize(27).fontWeight(FontWeight.Bold).fontColor(ink).margin({ top: 24 })
          .textAlign(TextAlign.Center).id('intro-title-' + index)
        Text(subtitle).fontSize(16).lineHeight(24).textAlign(TextAlign.Center).fontColor(ink).margin({ top: 8 })
        Row({ space: 6 }) {
          Glyph($r('app.media.ic_shield'), 14, green)
          Text('无需账号').fontSize(12).fontColor(subtle)
          Glyph($r('app.media.ic_lock'), 14, green)
          Text('端到端加密').fontSize(12).fontColor(subtle)
        }.margin({ top: 16 })
      }.width('100%')
    }.width('100%').height('100%').padding({ bottom: 44 }).align(Alignment.Center)
  }

  build() {
    Column() {
      Row() {
        if (this.step > 0) {
          Button('上一步').id('intro-back').fontColor(ink).fontSize(15).backgroundColor(Color.Transparent)
            .onClick(() => { if (!this.finished && this.step > 0) this.step--; })
        }
        Blank()
        if (this.step < 2) {
          Button('跳过').id('intro-skip').fontColor(subtle).fontSize(15).backgroundColor(Color.Transparent)
            .onClick(() => this.finish())
        }
      }.width('100%').height(48)
      Swiper() {
        this.slide(0, '欢迎使用 Unic', '让每一次复制更有用')
        this.slide(1, '连接你的设备', '核对设备指纹，双方批准后开始同步')
        this.slide(2, '随时找回记录', '在剪贴板中搜索文字、图片和文件')
      }.id('intro-pages').width('100%').layoutWeight(1).loop(false).index(this.step)
        .indicator(Indicator.dot().itemWidth(7).itemHeight(7).selectedItemWidth(20).selectedItemHeight(7)
          .color(line).selectedColor(ink).bottom(10))
        .onChange((index: number) => {
          if (!this.finished && this.step !== index) this.step = index;
        })
      if (this.step === 2) {
        Primary('开始使用', () => { if (this.step === 2) this.finish(); }, true)
      } else {
        Primary('下一步', () => { if (!this.finished && this.step < 2) this.step++; }, true)
      }
    }.padding({ left: 20, right: 20, top: 10, bottom: 24 }).height('100%').width('100%').backgroundColor(card)
  }
}
