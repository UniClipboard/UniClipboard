import { Snapshot } from './Engine';
import { card, line, warning, Arrow, blue, bytes, DividerRow, Explanation, Glyph, green, ink, Primary, red,
  SectionTitle, soft, subtle, Tile } from './Components';

@Builder
function Info(name: string, value: string, color: ResourceColor) {
  Row({ space: 12 }) {
    Text(name).fontColor(ink).fontSize(16).layoutWeight(1)
    Text(value).fontColor(color).fontSize(15).maxLines(2).constraintSize({ maxWidth: '62%' }).textOverflow({ overflow: TextOverflow.Ellipsis })
  }.width('100%').constraintSize({ minHeight: 50 }).padding({ left: 16, right: 16, top: 10, bottom: 10 })
}

@Component
export struct PreferencesPage {
  @Prop state: Snapshot;
  @Prop section: string;
  @Prop busy: boolean;
  @Prop granted: boolean;
  page: (section: string) => void = () => {};
  toggle: (enabled: boolean) => void = () => {};
  compose: () => void = () => {};
  @State expanded: boolean = false;

  @Builder
  private row(label: string, icon: Resource, color: ResourceColor, target: string, detail: string = '') {
    Row({ space: 12 }) {
      Tile(icon, color, 28, true)
      Text(label).layoutWeight(1).fontSize(16).fontColor(ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
      if (detail) {
        Text(detail).fontColor(subtle).fontSize(14).constraintSize({ maxWidth: '44%' })
          .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      Arrow()
    }.width('100%').constraintSize({ minHeight: 54 }).padding({ left: 15, right: 12, top: 10, bottom: 10 }).id('settings-' + target)
      .clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityRole(AccessibilityRoleType.BUTTON).onClick(() => this.page(target))
  }

  @Builder
  private main() {
    if (this.state.cloud?.status.signed_in) {
      SectionTitle('云服务')
      Column() {
        this.row(this.state.cloud?.status.email ?? '', $r('app.media.ic_cloud'), blue, 'account')
      }.borderRadius(22).backgroundColor(card)
      Explanation('登录后可使用官方中转等云功能，本地历史与设备直连无需登录。')
    }
    SectionTitle('剪贴板同步')
    Column() {
      Row({ space: 12 }) {
        Tile($r('app.media.ic_refresh_cw'), blue, 28, true)
        Column({ space: 3 }) {
          Text('设备同步').fontColor(ink).fontSize(16)
          Text(this.state.settings.value.sync.enabled ? '同步已开启' : '同步已暂停')
            .fontColor(subtle).fontSize(12)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        Toggle({ type: ToggleType.Switch, isOn: this.state.settings.value.sync.enabled })
          .id('sync-switch').enabled(!this.busy).selectedColor(green).onChange(this.toggle)
      }.width('100%').constraintSize({ minHeight: 66 }).padding({ left: 15, right: 16, top: 10, bottom: 10 })
      DividerRow(55)
      this.row('剪贴板访问', $r('app.media.ic_clipboard_list'), green, 'clipboard')
      DividerRow(55)
      this.row('本机名称', $r('app.media.ic_smartphone'), '#5E5CE6', 'name',
        this.state.settings.value.device_name.slice(0, 15))
    }.borderRadius(22).backgroundColor(card)
    Explanation('关闭同步后，仍可在本机保存和搜索历史记录。返回前台后恢复连接。')
    SectionTitle('通用')
    Column() {
      this.row('历史记录', $r('app.media.ic_clock'), '#FF9500', 'history')
      DividerRow(55)
      this.row('存储与缓存', $r('app.media.ic_hard_drive'), '#8E8E93', 'storage')
    }.borderRadius(22).backgroundColor(card)
    SectionTitle('其他')
    Column() {
      this.row('隐私', $r('app.media.ic_shield'), blue, 'privacy')
      DividerRow(55)
      this.row('关于', $r('app.media.ic_info'), '#8E8E93', 'about')
    }.borderRadius(22).backgroundColor(card)
  }

  private canRead(): boolean {
    return this.granted && this.state.capabilities?.effective.observe !== 'permission_required';
  }

  @Builder
  private clipboard() {
    Column({ space: 14 }) {
      Row({ space: 10 }) {
        Tile($r('app.media.ic_clipboard_list'), blue, 28, true)
        Text('使用系统粘贴控件').layoutWeight(1).fontSize(17).fontWeight(FontWeight.Bold).fontColor(ink)
      }.width('100%')
      Text('点按下方的“前往剪贴板”，打开“添加内容”。再点按系统“粘贴”按钮。只有获得系统临时授权后，Unic 才能读取剪贴板。')
        .fontColor(subtle).fontSize(14).lineHeight(21)
      Primary('前往剪贴板', this.compose, !this.busy)
    }.width('100%').padding(16).backgroundColor(card).borderRadius(22)
    Explanation('临时授权不会开启自动监听。应用退到后台后，需要重新授权。')
    SectionTitle('当前权限')
    Column() {
      Info('读取剪贴板', this.canRead() ? '可用' : '需要权限', this.canRead() ? green : warning)
      DividerRow(16)
      Info('写入剪贴板', this.state.capabilities?.effective.apply === 'unavailable' ? '不可用' : '可用', green)
      DividerRow(16)
      Info('自动监听', this.state.capabilities?.effective.observe === 'unavailable' ? '不支持' : '未开启', subtle)
    }.backgroundColor(card).borderRadius(22)
  }

  @Builder
  private storage() {
    SectionTitle('存储空间')
    Column() {
      Info('存储上限', bytes(this.state.settings.value.storage?.max_bytes ?? 0), subtle)
      DividerRow(16)
      Info('跨网络文件上限', bytes(this.state.settings.value.sync.cross_network_file_max_bytes ?? 0), subtle)
    }.backgroundColor(card).borderRadius(22)
    Explanation('超出跨网络上限的文件需要通过局域网直连传输。')
    SectionTitle('历史记录')
    Column() {
      this.row('保留策略', $r('app.media.ic_clock'), '#FF9500', 'history',
        (this.state.settings.value.history?.retention_days ?? 0) + ' 天')
    }.backgroundColor(card).borderRadius(22)
  }

  @Builder
  private account() {
    SectionTitle('当前账号')
    Column() {
      Info('邮箱', this.state.cloud?.status.email ?? '', subtle)
      DividerRow(16)
      Info('订阅方案', this.state.cloud?.usage.tier.toUpperCase() ?? '', blue)
    }.backgroundColor(card).borderRadius(22)
    SectionTitle('云中转用量')
    Column({ space: 12 }) {
      Row() {
        Text(bytes(this.state.cloud?.usage.used_bytes ?? 0)).fontColor(ink).fontWeight(FontWeight.Medium).fontSize(19)
        Blank()
        Text('共 ' + bytes(this.state.cloud?.usage.quota_bytes ?? 0)).fontColor(subtle).fontSize(14)
      }.width('100%')
      Progress({ value: this.state.cloud?.usage.used_bytes ?? 0, total: this.state.cloud?.usage.quota_bytes || 1,
        type: ProgressType.Linear }).color(blue).backgroundColor(soft).width('100%')
    }.width('100%').padding(16).borderRadius(22).backgroundColor(card)
    Explanation('单次中转上限为 ' + bytes(this.state.cloud?.usage.max_transfer_bytes ?? 0) + '。局域网直连不占用云中转流量。')
    SectionTitle('账号管理')
    Column() {
      Text('退出登录').fontSize(16).fontColor(red).height(50)
      DividerRow(0)
      Text('删除云账号').fontSize(16).fontColor(red).height(50)
    }.width('100%').backgroundColor(card).borderRadius(22)
      .onClick(() => { this.expanded = true; })
    if (this.expanded) { Explanation('当前为演示账号，无法执行真实账号操作。') }
  }

  build() {
    Scroll() {
      Stack({ alignContent: Alignment.TopStart }) {
        ForEach([this.section], (route: string) => {
          Column() {
            if (route === 'clipboard') { this.clipboard() }
            else if (route === 'storage') { this.storage() }
            else if (route === 'account') { this.account() }
            else if (route === 'history') {
              Column() {
                Info('自动清理', this.state.settings.value.history?.auto_cleanup ? '已开启' : '已关闭', subtle)
                DividerRow(16)
                Info('保留天数', (this.state.settings.value.history?.retention_days ?? 0) + ' 天', subtle)
                DividerRow(16)
                Info('记录上限', (this.state.settings.value.history?.max_items ?? 0) + ' 条', subtle)
              }.backgroundColor(card).borderRadius(22)
            } else if (route === 'privacy' || route === 'about') {
              Column({ space: 14 }) {
                Image($r('app.media.unic_mark')).width(72).height(72).borderRadius(17)
                Text('Unic').fontSize(23).fontColor(ink).fontWeight(FontWeight.Bold)
                Text(route === 'about' ? 'HarmonyOS · 0.1.0' : '仅在你操作时读取剪贴板。设备配对需要双方批准。')
                  .fontSize(15).lineHeight(22).fontColor(subtle).textAlign(TextAlign.Center)
              }.padding(24).width('100%').backgroundColor(card).borderRadius(22)
            } else { this.main() }
          }.width('100%').padding({ left: 16, right: 16, bottom: 96 })
            .transition(TransitionEffect.OPACITY.combine(TransitionEffect.translate({ x: 16 })))
        }, (route: string) => route || 'root')
      }.width('100%')
    }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Off)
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
