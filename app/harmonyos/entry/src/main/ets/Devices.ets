import { Device, Snapshot, deviceName, pending, peerInfo, Candidate, offersScope } from './Engine';
import { bg, card, Avatar, Arrow, blue, Cat, Explanation, coats, deviceIcon, DividerRow, Glyph, green, ink, peerColor,
  peerStatus, red, SectionTitle, soft, subtle, Tile } from './Components';
import { catFeaturesOf } from './shared/fingerprintCat';

function recommendedBy(candidate: Candidate): string {
  const name = candidate.introducers?.[0]?.name?.trim();
  return name ? '由 ' + name + ' 推荐' : '未提供推荐来源';
}

function category(peer: Device): string {
  return peerInfo(peer).split(' · ').slice(0, 2).join(' · ');
}

@Component
export struct DevicesPage {
  @Prop @Watch('classify') state: Snapshot;
  add: () => void = () => {};
  scan: () => void = () => {};
  select: (d: Device) => void = () => {};
  review: (d: Device) => void = () => {};
  @State private paired: Device[] = [];
  @State private requests: Device[] = [];
  aboutToAppear(): void { this.classify(); }
  private classify(): void {
    const order = ['已连接', '连接中', '已暂停', '离线'];
    const devices = this.state.devices ?? [];
    this.paired = devices.filter((d: Device) => d.trust === 'trusted')
      .sort((a: Device, b: Device) => order.indexOf(peerStatus(a)) - order.indexOf(peerStatus(b)));
    this.requests = devices.filter((d: Device) => !!d.lan_request_id || pending(d).length > 0);
  }
  private summaryText(): string {
    const paired = this.paired;
    const result: string[] = [];
    for (const status of ['已连接', '连接中', '已暂停', '离线']) {
      const count = paired.filter((d: Device) => peerStatus(d) === status).length;
      if (count) result.push((status === '已连接' ? '在线' : status) + ' ' + count);
    }
    return result.join(' · ');
  }

  @Builder
  private action(label: string, icon: Resource, solid: boolean, handle: () => void) {
    Row({ space: 5 }) {
      Glyph(icon, 15, solid ? bg : ink)
      Text(label).fontColor(solid ? bg : ink).fontSize(14).maxFontScale(1.25).fontWeight(FontWeight.Medium)
    }.backgroundColor(solid ? ink : soft).height(44).padding({ left: 12, right: 12 })
      .borderRadius(20).clickEffect({ level: ClickEffectLevel.LIGHT }).accessibilityRole(AccessibilityRoleType.BUTTON).onClick(handle)
  }

  @Builder
  private summary() {
    Column({ space: 14 }) {
      Row({ space: 12 }) {
        Stack() {
          Glyph(this.requests.length ? $r('app.media.ic_clock') : this.paired.length ? $r('app.media.ic_check') : $r('app.media.ic_plus'), 26, bg)
        }.backgroundColor(this.requests.length ? '#FF9500' : !this.paired.length ? blue : this.state.settings.value.sync.enabled ? green : subtle)
          .width(44).height(44).borderRadius(22)
        Column({ space: 4 }) {
          Text(this.requests.length ? '有设备等待核对' : !this.paired.length ? '连接你的设备' :
            this.state.settings.value.sync.enabled ? '同步就绪' : '同步已暂停')
            .fontSize(17).fontColor(ink).fontWeight(FontWeight.Bold)
          Text(!this.paired.length ? '添加另一台设备，开始同步剪贴板' :
            this.summaryText())
            .fontSize(13).fontColor(subtle)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      }.width('100%')
      Row({ space: 8 }) {
        this.action('添加设备', $r('app.media.ic_plus'), true, this.add)
        this.action('扫码配对', $r('app.media.ic_scan_line'), false, this.scan)
      }
    }.width('100%').padding(18).backgroundColor(card).borderRadius(23)
  }

  build() {
    Scroll() {
      Column() {
        this.summary()
        if (this.requests.length) {
          SectionTitle('待核对 · ' + this.requests.length)
          ForEach(this.requests, (d: Device) => {
            Row({ space: 12 }) {
              Tile(deviceIcon(d), '#FF9500', 34, true)
              Text(deviceName(d)).layoutWeight(1).fontSize(16).fontColor(ink).maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              Text('核对').fontColor(blue).fontSize(15)
              Arrow()
            }.id('review-peer').padding(15).backgroundColor(card).borderRadius(20).width('100%')
              .clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.review(d))
          }, (peer: Device) => peer.id)
        }
        if (this.paired.length > 0) {
          SectionTitle('已配对设备 · ' + this.paired.length)
          Column() {
            ForEach(this.paired, (peer: Device, i: number) => {
              if (i) { DividerRow(62) }
              Row({ space: 10 }) {
                Avatar(peer, 34)
                Column({ space: 5 }) {
                  Text(deviceName(peer)).fontSize(16).fontColor(ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                  Row({ space: 4 }) {
                    Text(category(peer) + ' ·').fontColor(subtle).fontSize(12).maxLines(1).flexShrink(1)
                    Text(peerStatus(peer)).fontColor(subtle).fontSize(12)
                  }
                }.alignItems(HorizontalAlign.Start).layoutWeight(1)
                Circle().width(8).height(8).fill(peerColor(peer))
                Arrow()
              }.padding({ left: 15, right: 12 }).width('100%').constraintSize({ minHeight: 72 }).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.select(peer))
            }, (peer: Device) => JSON.stringify(peer))
          }.borderRadius(23).backgroundColor(card)
        } else {
          SectionTitle('已配对设备 · 0')
          Column({ space: 10 }) {
            Glyph($r('app.media.ic_monitor_smartphone'), 42, subtle)
            Text('还没有配对的设备').fontSize(17).fontColor(ink).fontWeight(FontWeight.Medium)
            Text('在另一台设备上打开 Unic，使用配对码或二维码连接。').fontColor(subtle)
              .fontSize(14).lineHeight(21).textAlign(TextAlign.Center)
          }.width('100%').padding(25).borderRadius(22).backgroundColor(card)
        }
        if (this.state.candidates?.length) {
          SectionTitle('推荐设备 · ' + this.state.candidates.length)
          ForEach(this.state.candidates, (candidate: Candidate) => {
            Row({ space: 12 }) {
              Tile($r('app.media.ic_monitor_smartphone'), '#6A6A72', 34, false)
              Column({ space: 4 }) {
                Text(candidate.name?.trim() || '未命名设备').fontSize(16).fontColor(ink).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
                Text(recommendedBy(candidate)).fontSize(12).fontColor(subtle)
              }.alignItems(HorizontalAlign.Start).layoutWeight(1)
            }.id('recommended-device').width('100%').padding(15).backgroundColor(card).borderRadius(22)
          }, (c: Candidate) => JSON.stringify([c.device_id, c.name, recommendedBy(c)]))
          Explanation('推荐信息仅供参考。请通过“添加设备”发起配对，并在两台设备上核对指纹。')
        }
        SectionTitle('本机')
        Row({ space: 12 }) {
          Tile($r('app.media.ic_smartphone'), '#FF9500', 34, true)
          Column({ space: 4 }) {
            Text(this.state.settings.value.device_name).fontSize(16).fontColor(ink).maxLines(1)
            Text('HarmonyOS').fontSize(13).fontColor(subtle)
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        }.padding(16).width('100%').backgroundColor(card).borderRadius(22)
      }.width('100%').padding({ left: 16, right: 16, top: 12, bottom: 108 })
    }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Off)
  }
}

@Component
export struct FingerprintReview {
  @Prop peer: Device;
  @Prop detailed: boolean;
  @Prop busy: boolean;
  @Prop waiting: boolean;
  allow: (peer: Device, local: boolean) => void = () => {};
  close: () => void = () => {};
  reject: (peer: Device) => void = () => {};
  @State full: boolean = false;
  @State local: boolean = false;

  @Builder
  private option(title: string, selected: boolean, action: () => void) {
    Text(title).accessibilitySelected(selected).accessibilityRole(AccessibilityRoleType.BUTTON).fontColor(ink).fontWeight(FontWeight.Medium).fontSize(13).textAlign(TextAlign.Center)
      .maxFontScale(1.3).height(36).responseRegion({x: 0, y: -4, width: '100%', height:44}).layoutWeight(1).backgroundColor(selected ? card : Color.Transparent)
      .borderRadius(16).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(action)
  }

  private note(): string {
    if (this.waiting) {
      return this.detailed ? '请在对方设备上确认本次连接。' : '请在对方设备上确认局域网直连。已有的跨网络同步权限保持不变。';
    }
    if (this.peer.lan_request_id && this.peer.trust === 'trusted') return '允许这台设备在同一局域网内直连同步吗？已有的跨网络同步权限保持不变。';
    return this.peer.lan_request_id ? '同步剪贴板前，请核对指纹。' : '请确认两台设备上的指纹完全一致。';
  }

  @Builder
  private fingerprint() {
    Column({ space: 8 }) {
      if (catFeaturesOf(this.peer.fingerprint)) {
        Row() {
          this.option('像素猫', !this.full, () => { this.full = false; })
          this.option('完整指纹', this.full, () => { this.full = true; })
        }.width('100%').padding(2).borderRadius(17).backgroundColor(soft)
      }
      Column({ space: 8 }) {
        if (this.full || !catFeaturesOf(this.peer.fingerprint)) {
          Text(this.peer.fingerprint).id('peer-fingerprint').fontFamily('monospace').fontWeight(FontWeight.Bold)
            .fontSize(16).textAlign(TextAlign.Center).lineHeight(24).width(208).constraintSize({ maxWidth: '100%' }).fontColor(ink)
        } else {
          Cat({ fingerprint: this.peer.fingerprint, side: 78 })
          Text(coats[catFeaturesOf(this.peer.fingerprint)?.coat ?? 0]).fontSize(13).fontColor(subtle)
        }
      }.constraintSize({ minHeight: 104 }).width('100%').justifyContent(FlexAlign.Center)
    }.id('review-identity').width('100%').padding(12).backgroundColor(card).borderRadius(18)
  }

  @Builder
  private scope() {
    Row({ space: 8 }) {
      Column({ space: 4 }) {
        Text(this.local ? '仅局域网同步' : '自动同步').id('review-scope-label').fontSize(14).fontWeight(FontWeight.Medium).fontColor(ink)
        Text(this.local ? '离开局域网后暂停同步' : '优先直连，换网后继续同步')
          .fontSize(11).fontColor(subtle)
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      if (this.waiting) {
        Row({ space: 4 }) {
          Glyph($r('app.media.ic_check'), 17, green)
          Text('已选择').fontSize(13).fontColor(subtle)
        }.width(90).height(34).justifyContent(FlexAlign.Center)
      } else {
        Button(this.local ? '自动同步' : '高级设置').fontColor(ink).backgroundColor(soft)
          .fontSize(13).maxFontScale(1.3).width(90).height(34).padding({ left: 6, right: 6 }).responseRegion({ x: 0, y: -5, width: 90, height: 44 }).enabled(!this.busy)
          .clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => {
            if (this.local) this.local = false;
            else this.getUIContext().getPromptAction().showActionMenu({
              buttons: [{ text: '自动同步', color: blue }, { text: '仅局域网同步', color: ink }]
            }).then((result) => { this.local = result.index === 1; }).catch(() => {});
          })
      }
    }.id('review-scope').width('100%').padding({ left: 13, right: 13, top: 9, bottom: 9 }).backgroundColor(card).borderRadius(17)
  }

  @Builder
  private content() {
    Column({ space: 10 }) {
      Row({ space: 12 }) {
        Tile(deviceIcon(this.peer), '#FF9500', 38, true)
        Column({ space: 4 }) {
          Text(deviceName(this.peer)).id('review-name').fontSize(16).fontWeight(FontWeight.Bold).fontColor(ink)
            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(this.note()).fontSize(12).fontColor(subtle).align(Alignment.TopStart)
            .constraintSize({ minHeight: this.detailed ? 17 : 34 })
        }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      }.id('review-device').width('100%').padding(12).constraintSize({ minHeight: this.detailed ? 74 : 92 })
        .backgroundColor(card).borderRadius(18)
      if (this.detailed) {
        this.fingerprint()
        if (offersScope(this.peer) || this.local) { this.scope() }
      }
    }.width('100%')
  }

  build() {
    Column({ space: 10 }) {
      Scroll() { this.content() }
        .width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Auto)
      if (this.waiting) {
        Row({ space: 9 }) {
          LoadingProgress().width(19).height(19).color(blue)
          Text('已提交授权选择').fontSize(16).maxFontScale(1.35).fontColor(ink).fontWeight(FontWeight.Medium)
        }.id('review-waiting').width('100%').height(49).justifyContent(FlexAlign.Center)
          .backgroundColor(card).borderRadius(25)
      } else {
        Button(this.detailed ? '确认并连接' : '允许局域网直连').maxFontScale(1.4)
          .width('100%').height(49).fontSize(17).fontColor(bg).backgroundColor(ink).id('approve')
          .enabled(!this.busy && !!this.peer.fingerprint).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.allow(this.peer, this.local))
      }
      if (this.waiting && !this.peer.lan_request_id) {
        Button('关闭').fontSize(16).fontColor(blue).height(44).width('100%').backgroundColor(Color.Transparent).id('close-review')
          .enabled(!this.busy).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(this.close)
      } else if (this.peer.trust === 'pending' || this.peer.lan_request_id) {
        Button(this.waiting ? '取消' : '拒绝').fontSize(16).fontColor(red).height(44).width('100%').backgroundColor(Color.Transparent)
          .id('remove-peer').enabled(!this.busy).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.reject(this.peer))
      }
    }.id('peer-card').width('100%').layoutWeight(1)
  }
}
