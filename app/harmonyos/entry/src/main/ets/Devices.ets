import { Binding, Device, Snapshot, deviceName, pending, peerInfo, Candidate, offersScope, peerStatus } from './Engine';
import { bg, card, Avatar, Arrow, blue, Cat, Explanation, coats, deviceIcon, DividerRow, Glyph, green, ink, peerColor,
  red, SectionTitle, soft, subtle, Tile } from './Components';
import { catFeaturesOf } from './shared/fingerprintCat';

function recommendedBy(candidate: Candidate): string {
  return candidate.introducers?.map((source) => source.name).join('、') || '已配对设备';
}

const statusOrder: string[] = ['在线', '连接中', '状态未知', '离线', '已暂停', '无连接'];

@Component
export struct DevicesPage {
  @Prop @Watch('classify') state: Snapshot;
  add: () => void = () => {};
  scan: () => void = () => {};
  select: (d: Device) => void = () => {};
  review: (d: Device) => void = () => {};
  copy: (text: string) => void = () => {};
  move: (y: number) => void = () => {};
  refresh: () => Promise<void> = async () => {};
  @State private paired: Device[] = [];
  @State private managed: Device[] = [];
  @State private requests: Device[] = [];
  @State private candidate: string = '';
  @State private pulling: boolean = false;
  private scroller = new Scroller();

  aboutToAppear(): void { this.classify(); }
  private classify(): void {
    const devices = this.state.devices ?? [];
    this.requests = devices.filter((d: Device) => !!d.lan_request_id || pending(d).length > 0);
    this.managed = devices.filter((d: Device) => d.trust === 'trusted')
      .sort((a: Device, b: Device) => statusOrder.indexOf(this.status(a)) - statusOrder.indexOf(this.status(b)));
    this.paired = this.managed.filter((d: Device) => !d.lan_request_id && !pending(d).length);
  }
  private status(peer: Device): string { return peerStatus(peer, this.state.settings.value.sync); }
  private get ready(): boolean { return this.paired.some((peer: Device) => this.status(peer) === '在线'); }
  private summaryText(): string {
    if (!this.paired.length && this.requests.length) return '请核对设备指纹，确认是否批准连接。';
    if (!this.paired.length) return '扫码或使用配对码，在手机与电脑间安全同步剪贴板。';
    const result: string[] = [];
    for (const status of statusOrder) {
      const count = this.paired.filter((d: Device) => this.status(d) === status).length;
      if (count) result.push(count + ' 台' + status);
    }
    return result.join(' · ');
  }

  @Builder
  private action(label: string, icon: Resource, solid: boolean, handle: () => void) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: 5 }) {
        Glyph(icon, 15, solid ? bg : ink)
        Text(label).fontColor(solid ? bg : ink).fontSize(14).maxFontScale(1.2).fontWeight(FontWeight.Medium)
      }
    }.backgroundColor(solid ? ink : soft).height(38).padding({ left: 11, right: 11 })
      .accessibilityText(label).onClick(handle)
  }

  @Builder
  private summary() {
    Row({ space: 13 }) {
      Stack() {
        if (this.requests.length) { Glyph($r('app.media.ic_shield'), 22, Color.White) }
        else if (!this.ready) { Glyph($r('app.media.ic_monitor_smartphone'), 22, Color.White) }
        else { Glyph($r('app.media.ic_check'), 23, Color.White) }
      }.backgroundColor(this.requests.length ? '#FF9500' : !this.paired.length ? '#007AFF' :
        this.ready ? green : subtle)
        .width(44).height(44).borderRadius(22)
      Column({ space: 5 }) {
        Text(this.requests.length ? '有设备等待核对' : !this.paired.length ? '连接你的第一台设备' :
          !this.state.settings.value.sync.enabled ? '同步已暂停' : this.ready ? '同步就绪' : '暂无设备在线')
          .fontSize(17).fontColor(ink).fontWeight(FontWeight.Bold)
        Text(this.summaryText()).fontSize(14).fontColor(subtle).lineHeight(20)
        if (this.requests.length) {
          Button('立即核对').backgroundColor(ink).fontColor(bg).height(38).fontSize(15)
            .onClick(() => this.review(this.requests[0])).id('review-now')
        }
        Flex({ wrap: FlexWrap.Wrap }) {
          Row() { this.action('添加设备', $r('app.media.ic_plus'), !this.requests.length, this.add) }
            .margin({ right: 8, top: 7 })
          Row() { this.action('扫码配对', $r('app.media.ic_scan_line'), false, this.scan) }
            .margin({ top: 7 })
        }.width('100%')
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
    }.width('100%').alignItems(VerticalAlign.Top).padding({ left: 16, right: 12, top: 20, bottom: 18 })
      .backgroundColor(card).borderRadius(24).id('device-summary')
  }

  @Builder
  private pairedList() {
    SectionTitle('已配对设备 · ' + this.managed.length)
    Column() {
      ForEach(this.managed, (peer: Device, i: number) => {
        if (i) { DividerRow(62) }
        Row({ space: 11 }) {
          Avatar(peer, 39, this.status(peer))
          Column({ space: 4 }) {
            Text(deviceName(peer)).fontSize(17).fontColor(ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(this.status(peer)).fontColor(subtle).fontSize(13)
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          Arrow()
        }.padding({ left: 15, right: 12, top: 10, bottom: 10 }).width('100%').constraintSize({ minHeight: 73 })
          .clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.select(peer))
          .accessibilityRole(AccessibilityRoleType.BUTTON).accessibilityText(deviceName(peer) + '，' + peerInfo(peer) + '，' + this.status(peer))
          .id('paired-' + i)
      }, (peer: Device, i: number) => peer.id + ':' + peer.revision + ':' + i + ':' + this.status(peer))
    }.borderRadius(23).backgroundColor(card)
  }

  @Builder
  private suggested(item: Candidate) {
    Column({ space: 12 }) {
      Row({ space: 12 }) {
        Tile($r('app.media.ic_monitor_smartphone'), '#6A6A72', 34, false)
        Column({ space: 4 }) {
          Text(item.name?.trim() || '未命名设备').fontSize(16).fontColor(ink).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
          Text('由 ' + recommendedBy(item) + ' 推荐').fontSize(12).fontColor(subtle)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        Arrow()
      }.id('recommended-device').width('100%').clickEffect({ level: ClickEffectLevel.LIGHT })
        .accessibilityRole(AccessibilityRoleType.BUTTON).onClick(() => {
          this.candidate = this.candidate === item.device_id ? '' : item.device_id;
        })
      if (this.candidate === item.device_id) {
        Text('此设备尚未获得授权。配对前，请在两台设备上核对指纹。').fontSize(14).fontColor(subtle).lineHeight(21)
        Button('前往配对').width('100%').height(42).fontColor(blue).backgroundColor(soft).onClick(this.add)
      }
    }.padding(16).width('100%').margin({ bottom: 8 }).backgroundColor(card).borderRadius(21)
  }

  build() {
    Refresh({ refreshing: $$this.pulling }) {
      Scroll(this.scroller) {
        Column() {
          this.summary()
          if (this.requests.length) {
            SectionTitle('待核对 · ' + this.requests.length)
            ForEach(this.requests, (d: Device) => {
              Row({ space: 12 }) {
                Avatar(d, 39, '待核对')
                Text(deviceName(d)).layoutWeight(1).fontSize(16).fontColor(ink).maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                Text('核对').fontColor(blue).fontSize(15)
                Arrow()
              }.id('review-peer').padding(15).backgroundColor(card).borderRadius(20).width('100%')
                .accessibilityRole(AccessibilityRoleType.BUTTON).clickEffect({ level: ClickEffectLevel.LIGHT })
                .onClick(() => this.review(d))
            }, (peer: Device) => peer.id + ':' + peer.revision)
          }
          if (this.managed.length) { this.pairedList() }
          else if (!this.requests.length) {
            Explanation('还没有配对的设备')
          }
          if (this.state.candidates?.length) {
            SectionTitle('推荐设备 · ' + this.state.candidates.length)
            ForEach(this.state.candidates, (item: Candidate) => { this.suggested(item) },
              (c: Candidate) => JSON.stringify([c.device_id, c.name, recommendedBy(c)]))
          }
          SectionTitle('本机')
          Row({ space: 12 }) {
            Tile($r('app.media.ic_smartphone'), '#FF9500', 34, true)
            Column({ space: 4 }) {
              Text(this.state.settings.value.device_name).fontSize(16).fontColor(ink).maxLines(1)
              Text(this.state.self?.id ? '设备 ID  ···' + this.state.self.id.slice(-8) : 'HarmonyOS')
                .fontSize(13).fontColor(subtle).maxLines(1)
            }.alignItems(HorizontalAlign.Start).layoutWeight(1)
            if (this.state.self?.id) { Glyph($r('app.media.ic_copy'), 19, subtle) }
          }.padding(16).width('100%').backgroundColor(card).borderRadius(22).id('device-self')
            .enabled(!!this.state.self?.id).accessibilityRole(AccessibilityRoleType.BUTTON)
            .accessibilityText('复制本机设备 ID').onClick(() => { if (this.state.self?.id) this.copy(this.state.self.id); })
        }.width('100%').padding({ left: 18, right: 18, top: 14, bottom: 112 })
      }.width('100%').height('100%').align(Alignment.Top).scrollBar(BarState.Off)
        .onDidScroll(() => this.move(this.scroller.currentOffset().yOffset))
    }.width('100%').layoutWeight(1).onRefreshing(() => {
      this.refresh().finally(() => { this.pulling = false; });
    })
  }
}

@Component
export struct PeerPanel {
  @Prop peer: Device;
  @Prop status: string;
  @Prop busy: boolean;
  rename: (next: string) => void = () => {};
  sync: (link: Binding, enabled: boolean) => void = () => {};
  unpair: () => void = () => {};
  @State private name: string = '';
  @State private expanded: boolean = false;
  private input = new TextInputController();

  aboutToAppear(): void { this.name = deviceName(this.peer); }

  build() {
    Column() {
      Row({ space: 13 }) {
        Avatar(this.peer, 44)
        Column({ space: 4 }) {
          Text(deviceName(this.peer)).fontSize(17).fontColor(ink).fontWeight(FontWeight.Medium).id('peer-title')
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(peerInfo(this.peer)).fontSize(13).fontColor(subtle)
          Row({ space: 6 }) {
            Circle().fill(peerColor(this.status)).width(8).height(8)
            Text(this.status).fontColor(subtle).fontSize(13)
          }
        }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      }.padding(16).width('100%').backgroundColor(card).borderRadius(21)
      SectionTitle('同步')
      Column() {
        ForEach((this.peer.bindings ?? []).filter((link: Binding) => link.state === 'authorized'), (link: Binding, i: number) => {
          if (i) { DividerRow(16) }
          Row({ space: 8 }) {
            Text(link.instance_id === 'engine:lan' ? '局域网直连' : '跨网络同步').fontSize(16).fontColor(ink).layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: link.sync_enabled }).selectedColor(green)
              .enabled(!this.busy).id('peer-sync-' + i).onChange((value: boolean) => {
                if (value !== link.sync_enabled) this.sync(link, value);
              })
          }.padding({ left: 16, right: 16 }).width('100%').height(54)
        }, (link: Binding) => link.id + ':' + link.revision)
      }.width('100%').backgroundColor(card).borderRadius(21)
      SectionTitle('设备名称')
      Row({ space: 6 }) {
        TextInput({ text: this.name, placeholder: '设备名称', controller: this.input }).maxLength(60)
          .backgroundColor(Color.Transparent).fontColor(ink).layoutWeight(1).enabled(!this.busy)
          .id('peer-name-input').onChange((value: string) => { this.name = value; })
        Button('保存').fontColor(blue).backgroundColor(Color.Transparent).height(44).id('peer-rename')
          .enabled(!this.busy && !!this.name.trim() && this.name.trim() !== deviceName(this.peer))
          .onClick(() => { this.input.stopEditing(); this.rename(this.name.trim()); })
      }.padding({ left: 4, right: 6, top: 5, bottom: 5 }).width('100%').backgroundColor(card).borderRadius(20)
      SectionTitle('设备指纹')
      Column({ space: 12 }) {
        Row({ space: 10 }) {
          Cat({ fingerprint: this.peer.fingerprint ?? '', side: 42 })
          Text(this.expanded ? '收起指纹' : '查看完整指纹').fontColor(ink).fontSize(16).layoutWeight(1)
          Glyph($r('app.media.ic_chevron_down'), 17, subtle)
        }.width('100%').onClick(() => { this.expanded = !this.expanded; })
          .id('peer-show-fingerprint').accessibilityRole(AccessibilityRoleType.BUTTON)
        if (this.expanded) {
          Text(this.peer.fingerprint).fontFamily('monospace').fontColor(ink).fontSize(14)
            .textAlign(TextAlign.Center).id('device-fingerprint')
        }
      }.padding(14).width('100%').backgroundColor(card).borderRadius(21)
      Button('取消配对').fontColor(red).backgroundColor(card).margin({ top: 18 }).height(48)
        .width('100%').enabled(!this.busy).onClick(this.unpair).id('peer-unpair')
      Explanation('取消后将停止与此设备的所有同步。')
    }.width('100%')
  }
}

@Component
export struct FingerprintReview {
  @Prop peer: Device;
  @Prop detailed: boolean;
  @Prop busy: boolean;
  @Prop waiting: boolean;
  @Prop closeWhileWaiting: boolean = false;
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
      if (this.waiting && (this.closeWhileWaiting || !this.peer.lan_request_id)) {
        Button('关闭').fontSize(16).fontColor(blue).height(44).width('100%').backgroundColor(Color.Transparent).id('close-review')
          .enabled(!this.busy).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(this.close)
      } else if (this.peer.trust === 'pending' || this.peer.lan_request_id) {
        Button(this.waiting ? '取消' : '拒绝').fontSize(16).fontColor(red).height(44).width('100%').backgroundColor(Color.Transparent)
          .id('remove-peer').enabled(!this.busy).clickEffect({ level: ClickEffectLevel.LIGHT }).onClick(() => this.reject(this.peer))
      }
    }.id('peer-card').width('100%').layoutWeight(1)
  }
}
