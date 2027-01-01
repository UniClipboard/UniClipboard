# iOS 应用

先读 [Engine 公共契约](../../docs/contracts/engine-contract.md) 和 [0003](../../docs/decisions/proposed/0003-engine-sdk.md)。本目录是宿主：负责剪贴板、权限、主线程、通知；业务语义（配对、信任、同步策略）全部来自 Go 的 `engine`，不要在这里重新实现。

- 设备地址与配对票据是秘密，不要写进日志或界面之外的地方。
- 通过配对码进来的设备永远需要用户批准。
- 能力如实声明（`HostCapabilities`），不要用统一成功掩盖降级。

## SwiftUI development and review

Use [SwiftUI Pro](../../.agents/skills/swiftui-pro/SKILL.md) when designing,
implementing or reviewing SwiftUI in the app or its extensions. Read the
references relevant to the change before editing. Recheck the affected paths
against them before delivery.

| Change | Skill references | What to verify in Unic |
| --- | --- | --- |
| Screens and controls | `design.md`, `accessibility.md`, `localization.md` | Reuse shared controls and mobile translations. Check long labels, Dynamic Type, VoiceOver and both appearances. |
| Navigation and gestures | `navigation.md`, `views.md`, `resizability.md` | Check tap response, interrupted transitions and Reduce Motion. Preserve selection across iPad resizing and rotation. |
| State, lists and previews | `data.md`, `performance.md` | Keep stable row identity and localize frequent updates. Verify thumbnail lifetime and measure the affected interaction with `unic-bench`. |

Check the actual SDK, Swift language mode and target settings in
[Unic.xcodeproj](Unic.xcodeproj/project.pbxproj) before adopting API advice.
The app, Keyboard and Share support iOS 16.4. Live Activity supports iOS 17.
Gate newer APIs and retain working fallbacks. Preserve intentional UIKit
integration, the Engine boundary and the existing test workflow.

Follow [Presentation](README.md#presentation) and [Simulator acceptance](README.md#simulator-acceptance)
with `unic-e2e`. Use the `gestures` and `tablet` suites for the corresponding
changes. Inspect recordings for motion and input issues. Distinguish simulator
observations from physical device results.

[Upstream](https://github.com/twostraws/SwiftUI-Agent-Skill) ·
[Pinned revision](../../skills-lock.json) ·
[MIT license](../../.agents/skills/licenses/swiftui-pro.txt)
