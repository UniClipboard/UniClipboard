---
name: dev-loop
description: 编排 unic 仓库的端到端开发闭环（Coordinator 调度 Lody Agent Roles：Planner → Implementer → Verifier）。在规划、跨模块开发、修复复杂 Bug 或需要严格证据验收时启用，负责 S/M/L 任务分级、标准交接单流转、4 道硬门禁与返工熔断。
---

# dev-loop（unic 开发闭环编排手册）

For an issue labeled `devloop`, follow the [managed issue guide](../../../tools/issuebus/DEVLOOP.md).
For a new managed L1 issue, use the [single-worker fast track](../../../tools/issuebus/DEVLOOP.md#l1-fast-track) and open one ready PR after preflight. Keep one short context. Check `./devloop budget NUMBER` before further work.
Use `./devloop summary NUMBER` for a short handoff. Run `./devloop request NUMBER FILE --wait` once and resume on exit. Batch independent completed receipts with `./devloop receipts`. Do not poll from the model or wait for optional CodeRabbit. Inspect `./devloop metrics NUMBER` at handoff.
Recover the confirmed revision and owner before acting. Never use legacy
Issue Bus transitions on managed issues. Leave existing handoffs unchanged.

本手册面向 **Coordinator（总控会话）**，用于通过 **Lody Agent Roles** 将三个独立角色串成防漂移、可复核、不死循环的端到端交付闭环（各角色在 Lody 中可独立配置模型与思考等级）：

- **Planner**（Lody Role，只读）：架构规划、公共契约守门、失败清单与分层验收矩阵 → 输出《规划单》
- **Implementer**（Lody Role，读写，推荐模型如 Gemini 4 Hydrogen）：按《规划单》落地实现、守各端红线、同步活文档与基础自检 → 输出《交付单》
- **Verifier**（Lody Role，独立验证）：diff 红线审计、实跑各端 E2E、录制截图/录屏/receipt → 输出《验收回执》
- **文档收口**（仓库 Skill）：[maintain-docs](../maintain-docs/SKILL.md)

## 一、如何派活给 Lody Roles

1. 先按 Lody MCP 规则读对应帮助后，调用 `lody_catalog(action="agent_roles")` 查找工作区中的 `Planner`、`Implementer`、`Verifier` 角色 `id`。
2. 调用 `lody_session_create` 委派任务：
   - 传 `agentRoleId` 指定目标角色；
   - 传 `useCurrentSessionAsParent: true`（在同机以共享目录 Tab 运行，直接共享当前 worktree 与未提交改动；**不要**传 `workContext`）；
   - 每次 `prompt` 必须**完全自包含**（子 Tab 不继承父会话历史），原样附带上一环节交接单与必要背景；
   - 发起异步创建后直接结束本轮等待回调，**不要轮询 `lody_operation`**。
3. 同一角色需要继续返工时，优先用 `lody_session_chat` 发往该角色已有 Tab（保留其调查上下文），或按需新开 Tab。

## 二、先按任务规模与成本选通道（默认低 Token 优先）

> **省 Token 原则**：不要把所有任务都送进四角色接力。每个独立 Role Tab 都会产生冷启动与重复读码开销；**80% 的日常修复（S 级微改动、CI 红灯、局部 Bugfix）走 L1 单会话直通**，用 `go test -race` / `docscheck` / `lefthook` / CI / CodeRabbit 充当确定性 Verifier。

| 级别 | 适用场景 | 执行路径 | 推荐模型 |
|---|---|---|---|
| **L1（Fast Track / 单会话直通）** | S 级微改动、CI 红灯 / `-race`、局部 Bugfix、文档/文案修正（**不改 `docs/contracts/`、无复杂 UI 录证**） | **单会话端到端**（跳过 Coordinator / Planner / Verifier）：内联 3–5 行计划 → 修改 → 跑 `-race` + `docscheck` + `python3 tools/issuebus/issuebus.py check-escalation --base origin/main` → 建 Draft PR，交给 CI + CodeRabbit 复核；若被打回则唤醒**同一原会话**复用 Cache 修复（Issue 认领/接管细节见 [issue-bus](../issue-bus/SKILL.md)） | **`gpt-6.2-sol`（`high`）** |
| **L2（双会话最小闭环）** | 中等跨模块 Bugfix、Desktop / Mobile UI 交互改动（需要截图/E2E 录证，但不改公共契约） | **单实现会话**（自带简短内联计划，不单开 Planner/Coordinator）→ **按需仅唤起 1 次 `Verifier`** 执行 E2E 录证与视觉截图交付（Gate 4） | 实现优先 `gpt-6.2-sol`（`high`）或 `Implementer`；按需 `Verifier` |
| **L3（完整四角色重装闭环）** | 新 Decision、修改 `docs/contracts/` 公共契约、多端联动大特性、或 `check-escalation` 触发升级 | 完整三段：`Planner` + **强制 Gate 1 用户拍板** → 按独立可验收 Slice 循环执行 `Implementer → Verifier` → 统一 `maintain-docs` 落地收口 | 沿用下方 Lody Agent Roles 配置 |

> 仅在 **L3**（或 **L2** 需要独立 `Verifier` 录证时）启用下方第三节的多角色编排与交接单流转；**L1 任务严禁无故拆分多 Tab**。

### Performance checks at every level

Apply the [bench skill](../bench/SKILL.md) within the selected level. L1 performs these steps inline. For delegated work, include them in the relevant handoff.

1. **Planner** — Identify a user-visible operation and a cost that could change. For performance bugs, specify how to reproduce the symptom before fixing it. Record the starting commit, existing edits, workload, success condition and any coverage gap.
2. **Implementer** — Preserve initial evidence. Reconcile the planned workloads with the actual diff before delivery, including after intermediate commits. Address lasting coverage gaps and run the smallest applicable authorized comparison. Include the manifest and first failure location.
3. **Verifier** — Check that the workload exercised the changed behavior, validated its result and measured the intended cost. Check both source identities, sample sufficiency and verdict. Report skipped or blocked work separately. A successful quick run cannot establish an improvement.

## 三、标准闭环与 4 道硬门禁

1. **阶段 1 — 委派 `Planner`（只读）**
   - 传入用户需求、Bug 现象或 Issue 信息，要求产出标准**《规划单》**（含契约门禁标记、不变量、分步实施计划、失败清单与分层验收矩阵）。
   - **Gate 1（契约与方案门禁）**：
     - 若《规划单》标记 `NEED_USER_DECISION`（涉及 `docs/contracts/` 公共契约变更）或存在重大方案分歧 → **立刻暂停，向用户汇报并等待拍板**。
     - 契约不变且方案明确（或用户已批准）→ 进入阶段 2。

2. **阶段 2 — 委派 `Implementer`（读写）**
   - 原样转交**完整《规划单》**（及 Gate 1 用户决策），要求按计划实现、跑通基础自检并产出**《交付单》**。
   - **Gate 2（基础自检门禁）**：
     - 确认《交付单》中基础单测 / 编译 / `docscheck` 已绿灯且无未授权契约偏离；否则先让 `Implementer` 补齐。

3. **阶段 3 — 委派 `Verifier`（独立验证与录证）**
   - 把**《规划单》中的失败清单与验收矩阵 + 《交付单》**一并交给 `Verifier`，要求执行静态红线审计、实跑对应端 E2E 录证并产出**《验收回执》**。
   - **Gate 3（验收与熔断门禁）**：
     - `PASS` → 进入阶段 4。
     - `FAIL（打回 Implementer）` → 把失败详情与首错现场路径发给 `Implementer` 修复，修完后**必须重新走 `Verifier` 复验**。
     - **返工熔断**：围绕同一问题 `Implementer ↔ Verifier` 返工**最多 2 轮**。第 2 轮仍失败，或 `Verifier` 判定 `FAIL（升级 Planner）`（根因在架构或契约冲突），**立即熔断**，回到 `Planner` 重规划或升级给用户。

4. **阶段 4 — 视觉确认与收尾交付（Gate 4）**
   - **视觉门禁**：涉及 UI 改动且《验收回执》提供关键截图时，Coordinator 使用 `lody_upload`（`kind: "images"`）内联展示给用户；涉及**移动端 UI 改动**时，因 GitHub workflow 无法无头录屏手机端，还必须在建 PR 前本地录制视频/截图并通过 `gh pr comment <pr-num> --attach <文件>` 附在 PR 评论中展示（见 [pre-pr-mobile-ui-evidence](../../rules/pre-pr-mobile-ui-evidence.md)）；只有用户明确认可才记为视觉验收通过。
   - **诚实边界**：向用户汇报时明确区分 `PASS` 与 `NOT_RUN` 项，绝不把构建/单测包装成原生或真机通过。
   - **活文档与 PR 收口**：确保行为改动已同步 `docs/architecture/` 或 `docs/contracts/` 并通过 `go run ./tools/docscheck`（决策完成时调用 [maintain-docs](../maintain-docs/SKILL.md)）；创建 PR（含 Draft）前必须触发 [docs-site-reviewer](../../agents/docs-site-reviewer.md) 扫描 `docs-site/` 对外文档一致性（规则见 [pre-pr-docs-site-check](../../rules/pre-pr-docs-site-check.md)）；命中 `python3 tools/issuebus/issuebus.py check-automerge --base origin/main`（Tier 0/1）的极轻改动可建非草稿 PR 交由 `.github/workflows/pr-automerge.yml` 在全量 CI 绿灯后自动 Squash 合并，其余改动最高只建 **Draft PR**，绝不自动发版。
