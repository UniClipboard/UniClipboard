# UI 变更 PR 视觉证据（Desktop 与 Mobile）

修改任意 Desktop 或 Mobile 的 UI 或交互流程时（由 `.github/devloop.yml` 的 `pr_guards` `ui-visual-review` 强制守卫），必须在 **PR 描述（`body`）** 中附带真实截图或视频，用于人工 Gate 4 视觉验证。

该要求覆盖：
- **Desktop UI**：`app/desktop/boardui/**`、`app/desktop/internal/{desktopui,desktopkit,windowchrome}/**`、`app/desktop/**/*.swift`、`app/mac/**/*.swift` 等界面与交互代码（不含纯单元测试与 `testdata`）。
- **Mobile UI**：`app/expo/src/**`（不含 `src/engine/**` 与纯 `src/i18n/locales/**` 翻译）、`app/expo/{ios-keyboard,ios-intents,targets}/**` 以及原生 UI 模块。
- **其他前端界面**：`**/{ui,views,screens,components}/**` 与 `**/*.{tsx,jsx,css,vue,svelte}`（不含纯测试文件）。

> DevLoop 会在 `check` / `approve` / `integrate` 阶段自动检查 PR 描述中是否存在已上传的 GitHub 媒体附件，并将 Gate 4 审批强制提升为 `human`（人工视觉验收）。仅在 PR 评论或 CI 工件中上传、或写入未上传的本地相对路径均无法通过门禁。

## 执行步骤

1. **在创建或更新 PR 前，采集目标端真实截图或录像并保存到 `.artifacts/`（详见 [local-artifacts](local-artifacts.md)）。**
   - **静态布局、排版或样式变更**：使用截图；需要对比时附上改动前后的截图。
   - **动画、转场、手势、弹层、悬停反馈或缺陷修复流程**：优先使用录像（`.mp4` / `.mov` / `.gif`）。
   - **Desktop（macOS / Windows / Linux）**：
     - 优先使用本地真实渲染或 `unic-desktop-demo` / `tools/uipreview` 产出的 2x 截图与录屏；涉及系统级窗口、托盘、快捷面板或平台视觉问题时，在对应平台真实窗口采集，统一存放在 `.artifacts/ui-evidence/<topic>/`。
     - 桌面 CI 自动录屏（`.github/workflows/ui-preview.yml`）可作为补充，但 PR 描述必须包含可供人工直接审阅的截图或视频。
   - **Mobile（iOS / Android）**：
     - **声明式演示场景截图（静态界面/瞬态弹窗推荐）**：在 `app/expo/` 下使用 `npm run scenes:list` 与 `npm run scenes:capture -- --platform ios|android|both --scene <id> [--language zh-CN,en] [--theme light,dark]` 直接驱动隔离开发包渲染并导出干净的 PNG 与 `gh pr edit --attach` 片段（默认写入 `<repo>/.artifacts/mobile-demo-scenes/<timestamp>`），无需修改生产页面组件或使用 URL Scheme（详见[演示场景与截图指南](../../app/expo/README.md#demo-scenes-and-pr-screenshot-capture)）。
     - **移动端 E2E**：按[移动端 E2E 指南](../../app/expo/e2e/README.md#builds-and-suites)执行，在同一次测试中验证功能行为并采集截图或录像。
     - **iOS 模拟器**：
       - 截图：`xcrun simctl io booted screenshot .artifacts/ui-evidence/unic-ios-<scene>.png`
       - 录像：`xcrun simctl io booted recordVideo --codec=h264 .artifacts/ui-evidence/unic-ios-<flow>.mp4`
     - **Android 模拟器**：
       - 截图：`adb exec-out screencap -p > .artifacts/ui-evidence/unic-android-<scene>.png`
       - 录像：`adb shell screenrecord /sdcard/unic-android-<flow>.mp4` 后执行 `adb pull /sdcard/unic-android-<flow>.mp4 .artifacts/ui-evidence/`

2. **通过 `gh pr create --attach` 或 `gh pr edit --attach` 将媒体直接写入 PR 描述。**

   ```sh
   # 创建 PR 时直接上传并写入 PR 描述
   gh pr create \
     --title "..." \
     --body $'## Summary\n...\n\n## Visual Verification\n- 平台与场景说明\n' \
     --attach ".artifacts/ui-evidence/unic-ui-flow.mp4" \
     --attach ".artifacts/ui-evidence/unic-ui-result.png#修复后的页面效果"

   # 已有 PR 补充或更新视觉证据（追加或替换 PR 描述中的本地图片引用）
   gh pr edit <pr-number> \
     --attach ".artifacts/ui-evidence/unic-ui-flow.mp4" \
     --attach ".artifacts/ui-evidence/unic-ui-result.png#更新后的页面效果"
   ```

   - 图片路径后可用 `#` 添加替代文本；录像附件会以内联播放器显示，路径后直接结束。
   - 在 PR 描述中写明**平台、视口/主题与验证场景**。
   - 截图和录像**严禁**包含剪贴板秘密、个人信息、设备地址、配对票据或凭据。

3. **无法在本地采集目标平台视觉证据时，明确标为阻塞。**
   - 将视觉验收标为 `NOT_RUN`，在 PR 描述中写明阻塞原因，并保持 PR 为 Draft。
   - TypeScript、`go test`、`npm run verify` 与构建检查仅代表对应工程门禁，不能替代人工视觉验收；补齐真实视觉证据并通过人工 Gate 4 批准后才可合入。

4. **收尾与进程回收（遵守 [local-artifacts](local-artifacts.md)）。**
   - 关闭本次运行启动的模拟器、仿真器或临时演示进程。
   - 尚未创建 PR 或仅供用户本地审阅的截图/录像保留在 `.artifacts/` 目录并向用户报告路径（严禁提前删除）。
   - 仅在确认 PR 描述中媒体已成功渲染为 GitHub 附件链接且用户不再需要本地副本时，再按需清理对应子目录。
