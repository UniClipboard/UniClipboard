# 本地验证与视觉产物（`.artifacts/`）规范

截图、录屏、采集清单（`manifest.json`）、视觉对比图、性能/诊断导出报告等需要供用户审阅或后续附加到 PR 的本地产物统一称为 **artifact**，存放于仓库根目录的 `.artifacts/` 下。

## 目录约定

- **统一落盘路径**：`<repo-root>/.artifacts/<topic>/`（例如 `.artifacts/mobile-demo-scenes/<run>/`、`.artifacts/ui-evidence/<issue-or-pr>/`）。
- **版本控制隔离**：`.artifacts/` 已加入仓库根目录 [`.gitignore`](../../.gitignore)，严禁通过 `git add -f` 提交入库。
- **区分过程性临时文件与 artifact**：
  - **`.artifacts/<topic>/`**：人眼需要查看、对比或后续 `gh pr --attach` 上传的成果文件（截图、录屏、报告、manifest）。
  - **系统临时目录（`os.tmpdir()` / `TMPDIR`）**：仅用于单次运行的过程性缓存（构建中间产物、临时解压目录、隔离测试 profile），允许在命令 `finally` 阶段自动回收。

## 留存、展示与清理边界

1. **任务结束前不得擅自删除 artifact**：生成后必须保留在 `.artifacts/<topic>/` 中，禁止为了“收尾干净”把用户尚未查看或尚未上传 PR 的截图/录屏/报告删掉。
2. **交付时主动呈现路径与内联预览**：
   - 在回复中给出 `.artifacts/<topic>/` 及关键文件的可点击路径。
   - 宿主对话支持内联展示图片时（例如 Orca 内联可视化或 Lody `lody_upload`），同步在回复中直接呈现代表性截图，方便用户即时查验。
3. **进程与模拟器照常回收**：收尾时应关闭本次任务启动的模拟器、仿真器或后台守护进程，但保留 `.artifacts/` 下的产物文件。
4. **按需清理**：仅在用户明确要求清理，或已确认 PR 描述中的 GitHub 媒体附件成功渲染且不再需要本地副本时，才删除对应的子目录；不要整目录清空 `.artifacts/`。
5. **秘密零泄露**：artifact 中同样严禁包含剪贴板正文秘密、真实设备地址、配对票据或凭据。
