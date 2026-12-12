# 移动端 PR 视觉证据

修改 iOS 或 Android 的 UI 或交互流程时，在创建 PR 前采集本地截图或录像。
该要求适用于 `app/expo/src/**` 中的 UI 和交互代码、`app/expo/ios-keyboard/**`、
`app/expo/ios-intents/**` 以及原生 UI 模块。
创建 PR 后，使用 `gh pr comment --attach` 附上证据。CI 工件可作为补充。

## 执行步骤

1. **在创建 PR 前，使用本地模拟器采集证据。**
   - **移动端 E2E**。按[移动端 E2E 指南](../../app/expo/e2e/README.md#builds-and-suites)执行。在同一次测试中验证功能行为并采集截图或录像。
   - **iOS 模拟器**
     - 截图运行 `xcrun simctl io booted screenshot /tmp/unic-ios-<scene>.png`。
     - 录像运行 `xcrun simctl io booted recordVideo --codec=h264 /tmp/unic-ios-<flow>.mp4`。
   - **Android 模拟器**
     - 截图运行 `adb exec-out screencap -p > /tmp/unic-android-<scene>.png`。
     - 录像运行 `adb shell screenrecord /sdcard/unic-android-<flow>.mp4`。结束录制后，运行 `adb pull /sdcard/unic-android-<flow>.mp4 /tmp/`。
   - 验证动画、导航转场、手势、弹层或缺陷修复流程时，优先使用录像。
   - 验证静态布局、排版或样式时，使用截图。需要对比时，附上改动前后的截图。

2. **运行 `gh pr create` 后，立即附上证据。**

   ```sh
   gh pr comment <pr-number> \
     --body "移动端 UI 验收（<platform>，<scenario>）" \
     --attach "/tmp/unic-ios-flow.mp4" \
     --attach "/tmp/unic-ios-result.png#修复后的结果页"
   ```

   - 在图片路径后用 `#` 添加替代文本。录像附件会以内联播放器显示，路径后直接结束。
   - 在评论中写明平台和场景。截图和录像禁止包含剪贴板中的秘密、个人信息或凭据。

3. **无法启动目标模拟器时，记录阻塞原因。**
   - 将视觉验收标为 `NOT_RUN`，写明阻塞原因，并保持 PR 为草稿。完成视觉审查后再标为可合并。
   - TypeScript、`npm run verify` 和构建检查仅作为各自环节的结果。原生视觉验收以模拟器证据为准。

4. **上传成功后，清理本次运行的临时文件。**
   - 确认 `gh pr comment --attach` 成功后，删除本次运行生成的 `/tmp/unic-*` 临时媒体。
   - 关闭本次运行启动的模拟器。
