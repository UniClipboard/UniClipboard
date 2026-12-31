# 0080 Quick Panel 键位布局

- 状态：已归档
- 落地：[Desktop runtime](../../architecture/desktop-runtime.md)、[Quick Panel](../../contracts/desktop-quick-panel-contract.md)、[配置](../../contracts/local-service-config-contract.md)
- 日期：2026-12-29

## 问题

面板将普通字符直接交给搜索框，单键浏览与输入数字无法同时成立。直接覆盖现有快捷键还会破坏用户修改过的键位。

## 决策

每次打开面板读取一次布局。保留 Default 的平台键位、desktop.shortcuts 和直接输入路径。全局唤起、主窗口与悬浮快捷键始终独立。Vim 从 Normal 开始，Insert 允许输入，Visual 复用有序多选。先处理输入法、菜单和建议，退出输入保留搜索。数字按当前可见位置执行，不能在输入时粘贴。

desktop.quick_panel_layout 选择布局。desktop.quick_panel_layouts.<id>.modes.<mode> 按动作覆盖候选数组，省略继承，空数组禁用。自定义布局必须单层继承 default 或 vim 的原始定义，以免父布局的用户编辑悄悄改变其他布局。设置页按布局和模式显示有效键位，恢复时移除覆盖。拒绝未知动作、模式、歧义前缀和全局冲突。

## 取舍

采用 Go 内置定义以复用各平台动作和校验。仅显式使用布局时构造所需键表，无外部文件、启动注册或按键时解析配置。保持一个动作执行入口，复用原有目标检查和剪贴板权限。首版不接受脚本、递归继承或数字计数。
