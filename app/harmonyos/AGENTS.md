# HarmonyOS host

Read [the host map](../../docs/architecture/overview.md#native-harmonyos-client) and [the build and replay instructions](README.md).
Keep the application sandbox private. Use a disposable API 24 arm64 emulator and the development bundle for automation. A physical device and distribution signing require their own grants.
Keep OS permissions, file descriptors and UI lifecycle in this host. Keep identity, approval validation, synchronization and content leases in Engine. Do not log requests or raw device diagnostics. Keep the Android and iOS binding recipes independent.

## HarmonyOS skills

Use the matching project skill for work on this client.

| Task | Skill | Upstream revision |
| --- | --- | --- |
| Interaction design, gestures, motion and accessibility | [harmonyos-design](../../.agents/skills/harmonyos-design/SKILL.md) | [dososo/HarmonyOS-Design](https://github.com/dososo/HarmonyOS-Design/tree/9b830827211381767fd6511cae88218fac77a056/skills/harmonyos-design) |
| ArkTS and ArkUI implementation, lifecycle and performance diagnosis | [harmonyos-dev](../../.agents/skills/harmonyos-dev/SKILL.md) | [CoreyLyn/harmonyos-skills](https://github.com/CoreyLyn/harmonyos-skills/tree/cd2be39e242aac053dcefc8517ae9564c6faffcb/skills/harmonyos-dev) |
| Code review of state changes, asynchronous work and resource ownership | [harmonyos-review](../../.agents/skills/harmonyos-review/SKILL.md) | [CoreyLyn/harmonyos-skills](https://github.com/CoreyLyn/harmonyos-skills/tree/cd2be39e242aac053dcefc8517ae9564c6faffcb/skills/harmonyos-review) |

These community guides supplement the repository rules. Check platform behavior against [the target SDK](build-profile.json5) and Huawei documentation.
Use the iOS flow and HarmonyOS demo scenes as product references. Prefer native ArkUI controls for input, navigation and feedback.
For interaction changes, exercise the affected gestures, dismissal and repeated input in the [mobile suite](../../e2e/mobile/README.md#harmonyos-scenes). Verify live Engine effects separately from Demo visuals.
