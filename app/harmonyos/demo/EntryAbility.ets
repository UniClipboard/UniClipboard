import { UIAbility, Want } from '@kit.AbilityKit';
import { window } from '@kit.ArkUI';
import { initialize, runtime } from '../Provider';

export default class EntryAbility extends UIAbility {
  private scene: string = '';
  private stage?: window.WindowStage;

  onCreate(want: Want): void { this.scene = String(want.parameters?.['UNIC_DEMO_SCENE'] ?? ''); }
  onNewWant(want: Want): void { this.onCreate(want); this.load(); }
  onWindowStageCreate(stage: window.WindowStage): void { this.stage = stage; this.load(); }
  private load(): void {
    const page = this.scene && initialize(this.context, this.scene) ? 'Index' : 'Scenes';
    this.stage?.loadContent('pages/' + page);
  }
  onForeground(): void { AppStorage.setOrCreate('foreground', true); }
  onBackground(): void { AppStorage.setOrCreate('foreground', false); runtime?.suspend(); }
  onDestroy(): void { runtime?.close(); }
}
