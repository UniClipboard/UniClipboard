# Android Expo

## 按任务查阅

- 构建或启动 Expo 时，查阅[应用配置与启动指南](README.md)。
- 修改 React Native UI 或 SDK 用法时，查阅 [Expo 开发规范](../../docs/guidelines/expo-development.md)。
- 修改 Engine 桥接或运行时时，查阅[移动端架构](../../docs/architecture/overview.md#mobile-clients-and-in-process-engine)。
- 验证 UI 或交互变更时，查阅[移动端 E2E 指南](../mobile/e2e/README.md#builds-and-suites)。选择演示运行时或原生运行时，在同一次测试中验证行为并采集截图或录像。
- 预览瞬态弹窗（如 LAN 审批、配对审批、Send To 面板）或按场景采集 PR 静态截图时，查阅[演示场景与截图指南](README.md#demo-scenes-and-pr-screenshot-capture)，使用 `npm run scenes:list` 与 `npm run scenes:capture` 驱动 `src/engine/demoScenes.json`（产物默认写入仓库根目录 `.artifacts/mobile-demo-scenes/`，遵循[本地产物规范](../../.agents/rules/local-artifacts.md)），禁止为了截屏临时修改生产页面组件。
- 准备提交含移动端 UI 或交互变更的 PR 时，查阅 [PR 视觉证据规则](../../.agents/rules/pre-pr-ui-evidence.md)。创建 PR 前在本地模拟器采集截图或录像，并使用 `gh pr create --attach` / `gh pr edit --attach` 附带在 **PR 描述**中供人工视觉验收。

## Android development installs

Use `app.uniclipboard.android.dev` on physical Android devices and emulators.
Keep the development launcher icon consistent with the iOS development icon.

## Development rules

- Generate Android under `app/expo/android`. Keep all iOS build inputs in [the native project](../ios/README.md) and shared translations in `app/mobile/locales`.
- 演示和原生的 `UnicEngineRuntime` 实现共用同一棵 UI 树。发布构建排除演示运行时和演示数据。
- 锁定 Expo 57 依赖、UI 和导航版本。修改 SDK 用法前，查阅 Expo 57 对应版本的文档。
- 复用 `src/components/ui` 中的组件和各平台的设置行组件。共享 UI 禁止使用 `Platform.OS` 分支。平台差异使用按平台解析的文件。相同的页面结构继续共享。
- 复用支持整行交互的设置行组件。
- 运行 `npm run verify` 验收应用包。在模拟器上运行 `@e2e-dev/mobile` 验收原生交互。保留运行凭据和截图或录像。实现代码后禁止补写单元测试。
- 保留上游许可证声明。
