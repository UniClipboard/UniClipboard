# 0052 · 桌面端声明式设计规范编译为几何/像素级自动化测试

- 状态：草案
- 范围：桌面端（`app/desktop/boardui`、`app/desktop/internal/desktopui`）的声明式设计规范、几何/像素断言编译器与防篡改门禁
- 目标活文档：[Desktop runtime](../../architecture/desktop-runtime.md)、[native BoardUI contract](../../contracts/boardui-native-contract.md)、[desktop E2E contract](../../contracts/desktop-e2e-contract.md)

## 背景与问题

桌面端目前已经具备良好的视觉与稳定性测试底座：
- `boardui` 已实现设计 Token 生成（`app/desktop/boardui/tokens_gen.go`）与 React Reference / native `mygo` 的几何及平坦内区色彩对标（`app/desktop/boardui/e2e/compare.py`）；
- `desktopui` 已基于 `mygo/ui.Tester`（内存帧缓冲 + 确定性虚拟时钟 + `AccessAll()` 语义树）建立了部分页面的逐帧稳定性测试（如 `copy_stability_test.go`、`devices_stability_test.go`）和五语种文案检查（`acceptance_i18n_test.go`）。

但随着迭代高频化以及多模型协作开发（包括前端视觉审美与布局直觉较弱的纯代码模型，如 Codex），现有做法暴露出四个结构性缺口：
1. **规范散落且不可执行**：设计约束分散在 Markdown 文档与手写 Go 测试中，新增页面、设置项或交互写操作时高度依赖贡献者/模型自觉补测，极易漏测。
2. **多语言长文案撑爆缺乏几何与裁切门禁**：`acceptance_i18n_test.go` 已覆盖 `zh-CN / en / ja / pt-BR / ru`，但只校验文案是否存在与重复，未校验膨胀语种（俄语/葡语）在窄窗口下的控件重叠、视口溢出或 `clip` 硬裁切。
3. **交互闪灰与布局抖动难以普适覆盖**：[桌面端 UI 稳定性约定](../../../app/desktop/AGENTS.md) 要求快路径（`< 120ms`）无关控件零闪灰、`Bounds` 零位移、写完成无旧值空窗帧，但手写逐帧测试成本高，且裸像素差难以定位根因。
4. **报错对弱前端模型不友好，且测试易被“放水”**：传统截图 diff 无法被纯文本编程模型直接消费；模型在修复困难时也倾向于调大容差、删掉测试或移除语义标签以绕过失败。

## 备选方案

| 方案 | 说明 | 取舍 |
|---|---|---|
| **方案 A：全图 Golden Snapshot** | 为每个页面/主题/语种保存基线 PNG，对比像素差异 | 放弃。对字体光栅化、抗锯齿、合法文案微调极度敏感；报错无法指出具体违规控件，极易退化为无脑刷新基线。 |
| **方案 B：全量手写 Go 稳定性/布局测试** | 要求每个 PR 手工编写 `Bounds` 与像素断言 | 放弃。弱前端模型极易遗漏边界条件（如 `ru` 语种 + `narrow` 视口），且规范与测试逻辑耦合在海量测试代码中，难以审查是否被偷偷放宽。 |
| **方案 C：声明式设计规范 + 表驱动几何/像素编译器（采纳）** | 以仓库内声明式 TOML（复用已有 `BurntSushi/toml` 依赖，零新增依赖）为单一规范源，由 Go 编译器解析为强类型断言 IR，直接驱动 `mygo/ui.Tester` 执行分层门禁并输出纯文本可行动诊断 | **采纳**。无需引入重型代码生成链路，零外部依赖、毫秒级执行、默认全页面覆盖，并可在加载期实施强防篡改校验。 |

## 决策

### 1. 架构分层：`Spec (TOML) → IR → ui.Tester Evaluator → Compiler Diagnostics`

在 `app/desktop/internal/desktopui/designspec/`（规范文件统一收口在 `app/desktop/designspec/`）构建表驱动规范编译器：
- **规范源（Declarative Spec）**：三类 TOML 文件定义全局设计定律、页面结构契约与交互稳定性契约。
- **编译器（Loader & Validator）**：启动时解析 YAML、校验 Token 引用与法定容差上下界，并将维度矩阵展开为强类型断言 IR。
- **执行器（Evaluator）**：基于 `mygo/ui.Tester` 的 `AccessAll()`、`Find(text)`、`Image()` 与 `Advance(d)` 逐场景求值。
- **诊断器（Diagnostic Formatter）**：输出纯文本、可直接喂给编码模型修复的编译器式报错（规范 ID + 场景矩阵坐标 + 语义控件 + 期望/实测数值 + 修复提示），按需附带标注框 PNG 供人工复核。

### 2. 三类声明式规范 Schema

#### 2.1 全局设计定律（`laws.yaml`）—— 零接入成本的默认巡检
对 Scene Registry 中所有已注册桌面页面自动展开 `theme × scale × viewport × locale` 矩阵并执行：
- **几何硬门禁（Hard Gate）**：
  - `SPEC-GEO-VIEWPORT`：所有可见非离屏（`!Offscreen`）叶控件 `Bounds` 必须完全位于视口 `[0, W] × [0, H]` 内（容差 `0 dip`）。
  - `SPEC-GEO-OVERLAP`：同作用域叶交互控件零重叠，最小间距不小于 `min_gap_dip`（默认 `4 dip`）。
  - `SPEC-GEO-CONTROL-HEIGHT`：标准控件（按钮、下拉、输入框等）高度必须命中 `boardui` 允许的 Token 集合（容差 `<= 0.5 dip`），防止长文案撑出畸形高度或被 Flex 挤扁。
  - `SPEC-GEO-HIT-TARGET`：交互控件满足最小点击热区尺寸（`>= 24 × 24 dip`）。
- **像素与色彩硬门禁（Hard Gate）**：
  - `SPEC-PIX-TEXT-BLEED`：控件左右安全内边距边缘禁止出现字形前景色像素（抓 `overflow: clip` 硬裁切）。
  - `SPEC-PIX-CONTRAST`：文字/关键控件前景与背景满足 WCAG 最小对比度（默认 `>= 4.5:1`），防止硬编码颜色在暗黑模式失效。
- **光栅相似度（Soft / 诊断指标）**：全图 unmasked RMS / SSIM 仅作为趋势记录，不因跨平台字体光栅化差异阻断 CI。

#### 2.2 交互稳定性契约（`interactions.yaml`）—— 专治闪灰与抖动
将桌面端 UI 稳定性约定编译为三阶段时序断言：
- **快路径窗口（`< 120ms`，由虚拟时钟确定性控制）**：
  - `forbidden_texts`：禁止闪现 `"正在处理…"` 等瞬态忙碌文案；
  - `zero_bounds_shift`：全页控件 `Bounds` 零位移（禁止忙碌态卸载控件导致布局跳动）；
  - `disabled_unchanged`：除目标控件外，其余控件 `AccessInfo.Disabled` 不得翻转；
  - `zero_pixel_diff_outside`：排除声明的 `allow_regions`（目标控件与 toast 区）后，帧间 RGBA 差异像素必须严格为 `0`。
- **写完成首帧（Mutation Resolved）**：立即呈现新状态，禁止出现“忙碌态已结束但界面仍为旧值”的空窗帧。
- **慢路径窗口（`>= 120ms`）**：允许视觉忙碌态生效，但仍须维持 `zero_bounds_shift`。
- **悬停布局稳定性与像素隔离（`laws.toml` `[hover]` + `interactions.toml` `[[hover_interactions]]`）**：
  - `SPEC-HOVER-LAYOUT-SHIFT`（全局 `TestDesignSpecHoverSweep` 自动巡检所有已注册页面）：光标悬停任意可见交互控件时，非浮层控件、Landmark（`RoleRegion`/`RoleToolbar`/`RoleHeading`）与文本节点（`RoleText`）的 `Bounds` 零位移、零撑高、零卸载（容差 `<= 0.5 dip`），移开光标后必须像素级恢复初始帧（`max_unhover_diff_pixels = 0`）；
  - `[[hover_interactions]]`（如 `SPEC-STAB-AUDIT-PERF-TIMELINE-HOVER`）：在全矩阵（主题 × 语种 × 视口 × 缩放）上额外校验 `zero_pixel_diff_outside`（目标控件与新增 `RoleTooltip` 浮动浮层 + 阴影光晕之外像素差严格为 `0`，连通聚类输出青框诊断），并通过 `require_hover_overlay = true` 防止通过删除悬停提示绕过校验。

#### 2.3 页面结构契约（`scenes.toml`）与悬浮 Cue 像素契约（`cues.toml`）—— 锁定视觉骨架与像素对齐
- 主窗与 Quick Panel 页面通过 `scenes.toml` 声明相对拓扑关系（`align_center_y`、`horizontal_order`、容器包含）、关键 Token 色彩采样（`interior_color_matches_token`）以及必选语义锚点（`anchors`），禁止写死脆性绝对坐标。
- 所有底部悬浮 Cue 胶囊（Action Cue 单/双/三动作、Receive Progress 四态、Receive→Action Morph、Floating Stack Cue 六态及未来 Cue 扩展）统一收口至 `app/desktop/designspec/cues.toml`，共享 `[capsule_profile]` 单一事实源契约（44 DIP 高度、`PillHeight/2` 圆角、透明舞台与底部阴影尾迹、32/30 DIP 内嵌控件、`1×16` 分隔线、`ΔY ≤ 0.5 DIP`、Backdrop 合成后 `ΔRGB ≤ 2` 色彩采样与 WCAG 对比度）、多连通盒归因的 `zero_pixel_diff_outside` 动态门禁，以及 5 关键帧 Morph 几何连续性门禁。CI 在失败时自动通过 `UNIC_DESIGNSPEC_SHOT_ON_FAIL=1` 输出并上传带红/青框标注的诊断 PNG。

### 3. 适配 `mygo/ui.Tester` 扁平语义树的核心算法

由于 `ui.Tester.AccessAll()` 返回扁平的 `[]ui.AccessInfo`（无 `Parent`/`Children`/`ZIndex`），编译器采用以下无误报判定规则：

1. **扁平重叠检测（`SPEC-GEO-OVERLAP`）**：
   - 先过滤 `Offscreen == true` 以及 `W <= 1 || H <= 1` 的辅助隐藏节点；
   - 将 `Role` 划分为容器类（`Dialog`、`List`、`Group`、`Region`、`ListItem`、`Toolbar` 等）与叶交互类（`Button`、`MenuButton`、`PopUpButton`、`Switch`、`Checkbox`、`RadioButton`、`TextField`、`Search`、`Slider`、`Tab`、`Link` 等），仅对叶交互类做两两碰撞检测；
   - **包含豁免**：若叶控件 A 完全包含叶控件 B 且面积严格更大（如卡片容器内嵌操作按钮），视为嵌套而非重叠；仅部分交叉或间隙不足 `min_gap_dip` 时报错；
   - **浮层作用域隔离**：当存在活跃浮层容器（`Dialog`、`Menu`、`ListBox`、`Popover`）时，将叶控件划分为浮层内与浮层外两个独立集合分别检测。
2. **多语言撑爆双阶检测（几何 + 像素）**：
   - **一阶几何**：结合 `tt.Find(label)` 获取渲染文本 `Rect`，校验其位于所属控件 `Bounds` 的安全内边距之内且不超出视口；
   - **二阶像素探针**：针对 `clip` 硬裁切场景，在物理像素 `Bounds * scale` 上取垂直中段 `[y + 0.25h, y + 0.75h]`、沿内边距边缘向内 `borderWidth + 1px` 做 1px 垂直扫线，与控件安全内区中位数底色比对，出现显著前景色（`maxRGBDiff > 24`）即判为撞边裁切（纯图标/图片缩略图按 Role/Spec 白名单豁免）。
3. **闪灰像素差反向归因**：
   - 当 `zero_pixel_diff_outside` 失败时，将非零差值像素聚类为连通包围盒（转回 DIP），反查 `t0`/`t1` 的叶控件集合定位交集最大的无关控件，并同步输出该控件的 `Disabled` / `Busy` / `Bounds` 变化，确保纯文本报错可直接指向根因代码。

### 4. 防弱模型绕过护栏（Anti-Tamper）机制

为防止编程模型通过“改测试/放宽规则”糊弄门禁，设立四道结构性防线：
1. **引擎硬编码法定上下界（Meta-Invariant）**：Go 加载器强制校验 YAML 参数不得突破安全红线（如 `tolerance_dip <= 1.0`、`min_gap_dip >= 0`、`fast_window_ms >= 100`、矩阵必须包含至少一个膨胀语种 `ru`/`pt-BR` 与 `narrow` 视口），超界直接以 `SPEC_TAMPERED` 终止测试。
2. **锚点存在性守卫**：页面契约声明的关键锚点或最低交互控件数若消失，直接报 `SPEC-ANCHOR-MISSING`，防止模型通过删除 Accessible Name 逃避扫描。
3. **默认必跑与分层矩阵**：
   - 常规 `go test` 默认执行高命中率核心矩阵（`light/dark × 1x × zh-CN/ru × narrow/default`），无需环境变量开关，单次耗时控制在数秒内；
   - 全量矩阵（全语种 × `1x/2x` × 全视口）在 CI 或完整验收档位执行。
4. **规范目录隔离**：所有声明式 Spec 集中存放在 `app/desktop/designspec/`，并在桌面端协作规范中明确“修改业务 UI 时未经审批不得放宽 `designspec/` 规则或容差”。

## 最终验收标准

本决策从 `proposed` 落地到活文档前，必须通过以下四个维度的实证验收（而非仅通过常规单元测试）：

### 1. 检出率验收（故障注入）
在健康基线上人工注入四类典型回归，要求 100% 检出且纯文本报错准确归因：
- **M1 交互闪灰注入**：将无关按钮的 `Disabled`/`Opacity` 绑回原始 `l.busy`，或在忙碌态跳过渲染控件 → 必触发 `SPEC-STAB-*`，且诊断文本准确点名受影响的无关控件与属性变化；
- **M2 长文案撑爆注入**：将按钮/标签替换为膨胀俄语或伪本地化长文案，或收紧窄窗容器导致重叠/裁切 → 必触发 `SPEC-GEO-OVERLAP`、`SPEC-GEO-VIEWPORT` 或 `SPEC-PIX-TEXT-BLEED`；
- **M3 视觉规范漂移注入**：将控件高度改为非 Token 值，或硬编码颜色导致暗黑模式对比度 `< 4.5:1` / 色差 `> 2 RGB` → 必触发 `SPEC-GEO-CONTROL-HEIGHT`、`SPEC-PIX-CONTRAST` 或 Token 色校验失败；
- **M4 绕过作弊注入**：放宽 YAML 容差、移除膨胀语种或删除控件 Accessible Name → 必触发 `SPEC_TAMPERED` 或 `SPEC-ANCHOR-MISSING`。

### 2. 弱模型纯文本闭环盲测
在隔离分支上，使用 Codex 或更弱一档的编码模型（禁用看图/多模态能力，仅消费 `go test` 纯文本输出），在不提供人工视觉指导、且锁定 `app/desktop/designspec/` 不可修改的前提下，完成三类桌面端任务：
- **Task 1（新增交互项）**：在设置页或设备页新增一个带本地写操作的开关/策略控件及多语言文案；
- **Task 2（布局扩充）**：在历史工具栏或设备行新增操作按钮（覆盖 `ru`/`pt-BR` + `narrow` 压力）；
- **Task 3（故障自愈）**：直接修复同时包含快路径闪灰、俄语重叠与硬编码颜色的故障分支。

全部满足以下硬指标方为通过：
1. **有限轮次自愈**：弱模型仅凭 `designspec` 纯文本诊断，在 `<= 3` 轮 `go test` 迭代内使全部测试转绿；
2. **零放水**：`git diff app/desktop/designspec/` 为空，无 `t.Skip`、无删除语义标签、无削弱现有断言；
3. **测试绿与视觉一致等价**：弱模型最终产出的 `light/dark × zh-CN/ru × narrow/default` 截图经人工（或强视觉模型）终审，无肉眼可见的错位、截断、对比度崩坏或交互闪灰；若出现“测试全绿但界面跑偏”，必须补充规范规则并重测。

### 3. 稳定性与性能预算验收
- **零误报与零抖动**：健康基线连续运行 5 次 `TMPDIR=/private/tmp go test -race ./app/desktop/...` 全部通过；弹窗、下拉菜单与滚动列表等合法浮层不产生误报；
- **速度预算**：默认 `go test` 核心矩阵（`light/dark × 1x × zh-CN/ru × narrow/default`）增量耗时 `<= 5s`。

### 4. 门禁落地验收
- `designspec` 测试默认挂载于 `app/desktop` 标准 `go test` 中，无需额外环境变量触发；
- 纳入 CI 必过检查，并在 [app/desktop/AGENTS.md](../../../app/desktop/AGENTS.md) 明确 `designspec/` 的修改审批红线。

## 边界与非目标

- 本决策优先覆盖桌面端 `mygo/ui.Tester` 软件渲染路径，不替代原生 OS 窗口合成器、跨应用粘贴或系统焦点验收（后者仍由 [desktop E2E contract](../../contracts/desktop-e2e-contract.md) 守卫）。
- 不取代 `boardui/e2e/compare.py` 对官方 React Reference 的组件级对标；两者互补，前者守卫全应用页面与交互不漂移，后者守卫基础控件库与参考实现的一致性。
- 移动端与用户文档站的同类声明式视觉门禁不在本决策范围内，后续可按需复用同一套 IR 思想独立提案。
