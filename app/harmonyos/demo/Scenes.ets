import { common } from '@kit.AbilityKit';
import { card, PageBackground, ink, subtle } from '../Components';
import { catalog, initialize, Scene } from '../Provider';

@Entry
@Component
struct Scenes {
  @State scenes: Scene[] = [];
  aboutToAppear(): void {
    this.scenes = catalog(this.getUIContext().getHostContext() as common.UIAbilityContext);
  }
  build() {
    Stack() {
      PageBackground(false)
      Column() {
        Text('演示场景').fontSize(28).fontWeight(FontWeight.Bold).fontColor(ink)
          .width('100%').padding(18)
        List({ space: 10 }) {
          ForEach(this.scenes, (scene: Scene) => {
            ListItem() {
              Column({ space: 5 }) {
                Text(scene.description).fontSize(16).fontColor(ink)
                Text(scene.id).fontSize(12).fontColor(subtle)
              }.alignItems(HorizontalAlign.Start).padding(14).width('100%').backgroundColor(card)
                .borderRadius(17).id('scene-' + scene.id).onClick(() => {
                  if (initialize(this.getUIContext().getHostContext() as common.UIAbilityContext, scene.id)) {
                    this.getUIContext().getRouter().pushUrl({ url: 'pages/Index' });
                  }
                })
            }
          }, (scene: Scene) => scene.id)
        }.layoutWeight(1).padding({ left: 16, right: 16 })
      }.width('100%').height('100%')
    }.width('100%').height('100%')
  }
}
