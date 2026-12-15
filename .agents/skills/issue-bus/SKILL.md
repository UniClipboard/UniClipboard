---
name: issue-bus
description: Scan the unic GitHub Issue Bus, warn about expired claims, and take over stalled fixes in an isolated worktree. Use gpt-6.2-sol at high reasoning for L1 repairs and route verified fixes to the Tier auto-merge workflow or draft review.
---

# issue-bus（低 Token GitHub Issue 任务总线 + 超时接管手册）

For an issue labeled `devloop`, follow the [managed issue guide](../../../tools/issuebus/DEVLOOP.md).
For a new managed L1 issue, use the [single-worker fast track](../../../tools/issuebus/DEVLOOP.md#l1-fast-track) and open one ready PR after preflight. Keep one short context. Check `./devloop budget NUMBER` before further work.
Use `./devloop summary NUMBER` for a short handoff. Run `./devloop request NUMBER FILE --wait` once and resume on exit. Batch independent completed receipts with `./devloop receipts`. Do not poll from the model or wait for optional CodeRabbit. Inspect `./devloop metrics NUMBER` at handoff.
Recover the confirmed revision and owner before acting. Never use legacy
Issue Bus transitions on managed issues. Leave existing handoffs unchanged.

用 GitHub Issue 评论流充当“事件溯源黑板 + 软租约总线”，以 **L0 零 Token 确定性脚本 + L1 单会话直通** 替代昂贵的四角色接力，实现多会话/多机协作与防僵死超时接管。

> **模型与隔离硬约定**
> - **认领与修复会话优先使用 `gpt-6.2-sol`（`reasoning_effort: high`）**（在 Lody 中对应 Codex `agentConfigId: f11b498f-8b3e-4d67-8024-95c4d54a6283`，`modelId: "gpt-6.2-sol"`，`reasoningEffort: "high"`）。
> - 认领或接管后必须在**独立 worktree / 分支**中单会话端到端完成，**禁止**为 L1 任务拆分 `Coordinator → Planner → Implementer → Verifier` 四段会话。

## 一、结构化状态机与评论协议

每条总线控制评论末尾必须附加一条由 `tools/issuebus/issuebus.py format-marker` 生成的隐藏 HTML 元数据尾注（人类界面不可见，脚本确定性解析）：

```html
<!-- unic-bus: {"v":1,"state":"claimed","owner":"lody:<session-id>","host":"<hostname>","model":"gpt-6.2-sol:high","lease_until":"2026-12-08T11:30:00Z"} -->
```

| 状态 (`state`) | 含义 | 默认超时 / 流转 |
|---|---|---|
| 无标记 / `released` | 待认领 | 含 `bug` 且未打阻断标签（`status:needs-decision` / `status:blocked`）且无关联开放 PR → `claim_ready` |
| `claimed` | 已被 `owner` 认领，软租约生效 | 默认租约 **30 分钟**；若超期且无关联 PR 新活动 → `warn_ready` |
| `warned` | 已发出超时接管倒计时 | 默认宽限期 **15 分钟**（`takeover_at`）；宽限期内无回复/无 PR 推送 → `takeover_ready` |
| `pr_opened` | A PR is open. Record its number in `pr` and apply `status:ready-for-test`. | A PR merged into the default branch closes its linked issue after applying `status:verified`, if the issue is ready for test, in progress, or already verified and has no blocking label. Use `Fixes #<num>` to create the link. Closing an unmerged PR requeues the issue to `status:triage` (`released`). Maintainers can also requeue it with `/requeue` or `/resume`. |
| `needs_decision` | 触发 L3 升级门禁（公共契约 / 方案分歧 / 需视觉确认） | 停止自动处理，打 `status:needs-decision` 标签等待人工拍板；维护者拍板后在评论中附 `/resume`（或 `/requeue`），或直接移除 `status:needs-decision` 切回 `status:triage`，由 `.github/workflows/issue-bus-resume.yml` + L0 扫描器自动重新入队（无需敲 CLI） |

## 二、L0 确定性巡检与有界并发派发（省 Token + 高吞吐）

每次定时触发（默认每 15 分钟）或手动巡检时，**第一步必须先跑 L0 脚本**（不要让 LLM 自己翻 Issue 列表）：

```sh
python3 tools/issuebus/issuebus.py scan --check-ci --max-in-flight 3
```

- 若输出 `"action": "noop"`（无待办，或当前 `in_flight` 已达 `max_in_flight` 并发上限）→ **立刻结束本轮**（零额外探索、零代码读取）。
- 若有可处理项，按以下规则**并发派发**：
  1. **`warn_ready`**（极快，不占并发槽位）→ 一次性全部执行 `transition --state warned` 发 15 分钟倒计时预警；
  2. **`ci_red`**（`main` CI 红灯且尚无对应 Issue）→ 建单写清首个变红 SHA 与 Run URL，并优先占用 1 个槽位；
  3. **`dispatch_batch`**（已按 `takeover_ready` > `claim_ready` 排序并截断到 `available_slots = max_in_flight - in_flight`）→ 对批次内的每个 Issue **并发调用 `lody_session_create`**，为每个 Issue 起一个独立 worktree 的 L1 单会话（`gpt-6.2-sol` `high`），派发完立刻结束巡检会话，**不阻塞等待子会话完成**。

## 三、L1 单会话认领 / 接管闭环（`gpt-6.2-sol` `high`）

> 若当前会话不是 `gpt-6.2-sol`（`high`）且需要委派独立修复会话，调用 `lody_session_create` 显式指定 `agentConfigId: "f11b498f-8b3e-4d67-8024-95c4d54a6283"`、`modelId: "gpt-6.2-sol"`、`reasoningEffort: "high"`，并在独立 worktree/分支中运行。

0. **Enable CI auto-delivery in the execution session**
   - Before editing, call `lody_automation` with `configure` in the current Lody execution session. Set `autoDeliver.fixCi: true` and `autoDeliver.merge: false`. Then call `settings` and confirm both values.
   - Link the PR to this execution session. If it is not linked yet, use `lody_session_manage` with `pr_link` before ending the task.
   - When a GitHub check fails, Lody will resume this session. Continue in the same worktree and update the same PR.
   - If configuration or PR linking fails, report that CI auto-delivery is not enabled and state the reason. Do not claim that CI failures will resume automatically.

1. **发认领/接管评论 + 同步状态标签 + 15 秒乐观锁防脑裂**
   - 使用 `transition` 一步完成“发带尾注评论 + 互斥切换 `status:*` 标签”（自动移出 `status:triage` 并加上 `status:in-progress`）：
     ```sh
     python3 tools/issuebus/issuebus.py transition \
       --issue <num> --state claimed --owner "lody:<session-id>" \
       --model "gpt-6.2-sol:high" \
       --body "Taking this in an isolated worktree (branch: fix/issue-<num>)."
     ```
   - **等待 15 秒后执行防脑裂回读**：
     ```sh
     python3 tools/issuebus/issuebus.py fencing-check --issue <num> --owner "lody:<session-id>"
     ```
     若返回 `"won": false`（已有更早认领者），**立即放弃并退出**，避免重复开发。

2. **单会话内联规划与根因修复**
   - 先读 [LESSONS.md](../../../LESSONS.md) 与受影响模块的架构/契约页，写 3–5 行内联计划（不单开 Planner）。
   - 若定位后发现需要修改 `docs/contracts/` 公共契约、涉及产品/UI 方案分歧，或无法安全复现：
     - 不强行改码，执行 `transition --issue <num> --state needs_decision --owner "lody:<session-id>" --body "<调查结论与待拍板项>"`（自动贴 `status:needs-decision` 并移除 `status:in-progress`）后退出。
   - **作用域卫生（Scope Hygiene）**：修复途中若偶遇无关 Bug 或数据竞争，**严禁顺手夹带**；单独 `gh issue create` 建新单回投总线，并在当前 Issue 收尾说明中引用新单号。

3. **确定性自检 + L1→L3 升级门禁（0 Token Verifier）**
   - 跑受影响包的 `TMPDIR=/private/tmp go test -race <pkgs>` 与 `go run ./tools/docscheck`；
   - 跑 L1→L3 升级门禁：
     ```sh
     python3 tools/issuebus/issuebus.py check-escalation --base origin/main
     ```
     若返回 `escalate: true`（触碰 `docs/contracts/`、`docs/decisions/`、改动 >8 文件或改 `go.mod` 漏更 Nix `vendorHash`），按提示补齐或升级人工/L3，**不得硬推**。
   - 遵守 `lefthook` 严格 lint 门禁与 `pre-pr-docs-site-check` 规则。
   - **移动端 UI 录屏/截图门禁**：只要改动涉及移动端 UI（`app/expo/` 界面或交互），因 GitHub workflow 无法录屏手机端，**建 PR 前必须在本地模拟器/真机完成录屏或截图，建 PR 后立即通过 `gh pr comment <pr-num> --body "..." --attach <视频或截图路径>` 上传展示**（细则见 [pre-pr-mobile-ui-evidence](../../rules/pre-pr-mobile-ui-evidence.md)），并保持 Draft PR 等人工视觉确认。

4. **Open the PR according to Tier eligibility**
   - After verification and escalation checks pass, run `python3 tools/issuebus/issuebus.py check-automerge --base origin/main` on the final diff before opening the PR.
   - PNG screenshots under `docs-site/public/images/docs/` count as Tier 0 documentation assets. The usual file and line limits and denylist still apply.
   - For `eligible: true`, open the PR ready for review. If the fix already has a draft PR, mark it ready for review. The [PR auto-merge workflow](../../../.github/workflows/pr-automerge.yml) handles squash merge after hosted checks and review gates pass.
   - For `eligible: false`, open a draft PR for review. Leave merge execution to a maintainer and publication to the separate release workflow.
   - Include `Fixes #<num>` and the verification results in either PR. Run `transition --issue <num> --state pr_opened --owner "lody:<session-id>" --pr <pr-num> --body "<PR link and verification summary>"` to set `status:ready-for-test`.
   - Keep the PR linked to the execution session after opening it. `autoDeliver.fixCi` resumes the same session when CI fails. For valid CodeRabbit feedback, use `lody_session_chat` to resume the same session. Continue in the original worktree and update the same PR.

## 四、Issue 公开回复写作硬约束（直白、抓重点、禁止车轱辘话）

发到 GitHub Issue 的公开评论面向用户与维护者，必须遵守：

1. **最前面必须带 AI 助手代理声明**：使用维护者账号回复任何 Issue 时，**第一行必须声明由 AI 助手代理回复**（`issuebus.py transition` 会按正文语言自动补全；若直接调用 `gh issue comment` 必须手动放在最前面）：
   - 中文：`> 🤖 本消息由 AI 助手代理回复，如有偏差请随时指正。`
   - 英文：`> 🤖 This reply was posted by an AI assistant on behalf of the maintainer.`
2. **先给结论，严格控长**：整条评论控制在 **3–6 行（约 120–180 字内）**，用短句和要点列表，禁止长篇技术论文。
3. **跟随提单人语言**：中文 Issue 用中文回复，英文 Issue 用英文回复。
4. **说人话，隐藏内部实现**：
   - **禁止**堆砌底层 OS API（如 Win32 函数名）、源码行号、内部日志事件字段名或外部技术文档链接；
   - **禁止**要求普通用户写采样脚本或手工筛字段；如需协助，最多给 **1–3 步普通人 1 分钟内能做完的操作**（如关闭某开关复测、导出诊断日志压缩包）。
5. **禁止写内部自检流水账**：
   - **禁止**在公开评论里罗列 `docscheck` 基线警告数、空 diff 的 `escalation` 检查结果、无关平台的 `-race` 跑分等内部过程。
6. **精简模板**：
   - `claimed`：1 句话说明已接手排查。
   - `needs_decision`：`目前判断`（1–2 句大白话）+ `需要确认`（最多 2–3 条简单步骤或选项，并提示维护者回复 `/resume` 即可自动继续）。
   - `pr_opened`：1 句说明根因与改法 + PR 链接。

## 五、定期有效性评估

运行以下命令即可一键统计过去 14 天的认领/接管次数、双 PR 碰撞、P50/P90 闭环耗时、Agent PR 合并率、自动合并情况与回滚次数：

```sh
python3 tools/issuebus/issuebus.py metrics --days 14
```
