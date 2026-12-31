# 原生 Android 开发技能

以下技能供 [原生 Android 工程](../../app/android/README.md) 使用，均按 [Apache 2.0](ANDROID-SKILLS-LICENSE.txt) 许可引入。只收录技能说明和参考资料。

| 用途 | 技能 |
| --- | --- |
| 设计组件、插槽和 Modifier | [compose-component-design](compose-component-design/SKILL.md) |
| 管理状态和副作用 | [compose-state-and-effects](compose-state-and-effects/SKILL.md) |
| 处理协程取消和 Flow 订阅 | [kotlin-concurrency-and-flow](kotlin-concurrency-and-flow/SKILL.md) |
| 实现动画和页面过渡 | [compose-animations](compose-animations/SKILL.md) |
| 处理键盘导航和无障碍焦点 | [compose-focus-navigation](compose-focus-navigation/SKILL.md) |
| 避免系统栏和软键盘遮挡内容 | [edge-to-edge](edge-to-edge/SKILL.md) |
| 排查重组和布局开销 | [compose-performance](compose-performance/SKILL.md) |
| 编写界面交互、语义和截图测试 | [compose-ui-testing-patterns](compose-ui-testing-patterns/SKILL.md) |

## 来源与本地调整

- Google 的 [android/skills v1.0.29](https://github.com/android/skills/tree/c3391a1fd07434c7d4e4b34838cbca26e5f569d0/system/edge-to-edge) 提供 `edge-to-edge`。本地使用共享许可证，并按本仓库的原生工程说明构建。
- 其余七项来自 [Chris Banes 的 skills 2026.12.30](https://github.com/chrisbanes/skills/tree/5546be3a4516fc9424cdfcdcb81cf6d5fe976392/skills) 下的同名目录。更新时保留本仓库的构建和性能验证入口，以及指向上游 Kotlin 控制流指南的链接。
