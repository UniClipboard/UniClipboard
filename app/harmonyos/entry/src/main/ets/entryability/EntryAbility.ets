import { UIAbility, Want } from '@kit.AbilityKit';
import { window } from '@kit.ArkUI';
import { connection } from '@kit.NetworkKit';
import { systemShare } from '@kit.ShareKit';
import { fileUri } from '@kit.CoreFileKit';
import { Draft } from '../Engine';
import { invoke } from '../native/Bridge';
import { initialize, runtime } from '../Provider';

export default class EntryAbility extends UIAbility {
  private monitor?: connection.NetConnection;

  private shareSequence: number = 0;

  onCreate(want: Want): void {
    initialize(this.context);
    this.receive(want);
  }

  onNewWant(want: Want): void {
    this.receive(want);
  }

  private async receive(want: Want): Promise<void> {
    const step = ++this.shareSequence;
    if (want.action !== 'ohos.want.action.sendData') return;
    try {
      const records = (await systemShare.getSharedData(want)).getRecords();
      if (step !== this.shareSequence || records.length !== 1) return;
      const record = records[0];
      const item: Draft = { text: '', uri: '' };
      if (record.uri) {
        const value = new fileUri.FileUri(record.uri);
        // An external intent must never designate a private sandbox path.
        if (value.scheme !== 'file' || !value.authority || value.authority === this.context.applicationInfo.name ||
          value.path.split('/').includes('..')) return;
        item.uri = record.uri;
        item.name = value.name;
      } else if (record.content && record.utd === 'general.plain-text') {
        item.text = record.content;
      } else return;
      AppStorage.setOrCreate('incoming', item);
    } catch {
      if (step === this.shareSequence) AppStorage.setOrCreate('shareError', true);
    }
  }

  onWindowStageCreate(stage: window.WindowStage): void {
    try {
      stage.loadContent('pages/Index').catch(() => this.context.terminateSelf());
      stage.on('windowStageEvent', (event: window.WindowStageEventType) => {
        if (event === window.WindowStageEventType.INACTIVE || event === window.WindowStageEventType.HIDDEN) {
          AppStorage.setOrCreate('nearbyOpen', false);
        }
      });
      this.monitor = connection.createNetConnection();
      this.monitor.on('netAvailable', () => { invoke<void>('network').catch(() => {}); });
      this.monitor.on('netLost', () => { invoke<void>('network').catch(() => {}); });
      this.monitor.register(() => {});
    } catch {
      // Missing network monitoring must not prevent offline history access.
      this.monitor = undefined;
    }
  }

  onForeground(): void {
    AppStorage.setOrCreate('foreground', true);
  }

  onBackground(): void {
    AppStorage.setOrCreate('foreground', false);
    runtime.suspend().catch(() => {});
  }

  onDestroy(): void {
    this.shareSequence++;
    AppStorage.delete('incoming');
    runtime.close().catch(() => {});
    this.monitor?.unregister(() => {});
  }
}
