# Desktop BoardUI compositions

This internal package owns Unic-specific layouts and presentation state
adapters. It depends on the public `app/desktop/boardui` package and maintained
mygo behavior primitives. Engine, CLI and service code must not depend on it.

The former platform UI Kit, raw CSS token snapshot, token parser/generator,
platform glyph overrides and skin selection are removed. There is one
source-bound semantic theme. Named tag colors map to BoardUI status semantics;
persisted custom tag hex colors remain caller data. OS window frames, keyboard
modifiers and system tray/Dock menus stay with the host.

The public controls own paint. This package preserves caller-owned values,
change/submission results, virtualized selection, paging, search-token editing,
async cancellation and safe confirmation defaults. These application
compositions are not claims that all official BoardUI controls or templates
were ported. Mature mygo editors, menu builders and focus scopes remain the
behavior implementation.

`make desktop-e2e CASE=boardui-composition` exercises the retained complete-view
component scenarios and emits PNG evidence. The production migration replay
also drives the full history/settings/Quick Panel compositions. See the
[native presentation contract](../../../../docs/contracts/boardui-native-contract.md).

Code-defined colors use `Kit{Dark: dark, Colors: colors}` with an immutable
`boardui.ColorTheme`. See the [theme guide](../../boardui/README.md#code-defined-color-themes). Public controls, application paint and native primitive defaults use that same theme.

## Adaptive layout

Use DIP throughout. The shell converts the client width with `ScaledWidth`
and passes `WorkspaceMetrics` to the workspace kit. A component's `Size()`
already excludes siblings. Deduct only its own padding and gaps. Prefer
native wrapping to a width subscription. When the number of virtual rows or
the kind of split must change, use `CardGrid.Columns` or `SplitDensity` with
`k.ReflowWidth(measured)` and observe the resulting tier. A standalone kit
uses the measured width directly.

For a new settings preview, mount one instance inside `SettingsContent` and
a `SettingsGroup`. Supply the artwork and controls as callbacks. For example,
the page can receive a translated label, image renderer and action handler.

```go
func showExample(k desktopkit.Kit, label, help, action string, media, selector, try func()) {
    k.SettingsPreview(desktopkit.SettingsPreviewProps{
        Label: label, AspectRatio: 8.0 / 3,
        Media: media, Selector: selector,
        Description: func() { k.Text(help, desktopkit.TextProps{Role: desktopkit.RoleCaption}) },
        Action: func() {
            k.Button(action, desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).OnClick(try)
        },
    }).Key("example")
}
```

Return `desktopkit.SettingsPreviewMinimum` from the workspace's
`MinimumWidth` reader while this section is selected. Subscribe to the
section's revision there. Other sections can return zero. The minimum
includes page margins, group borders and row padding. The preview reserves
the media height and description space, centers the artwork within its
aspect ratio and lets the controls move below it as a unit. Bind a player
to the selected sample and dispose it on unmount. Resizing at fixed zoom
must not decode it again. Changing application zoom remounts the scaled root.

- Use `SettingsRow` for a form label, description and controls. `Embedded`
  omits the outer padding in a nested block. `KeepControlsInline` reserves
  a fixed control while the label shrinks or wraps.
- Use `CardGrid.Row` and `Cell` for wrapping cards. Use `Width(count)` to
  request a particular capacity from the shell, adding only outer insets.
- Use `frame.Layout.Toolbar` for unified toolbar capacity. `CommandText`
  drops secondary labels below 600 DIP and essential labels below 480 DIP.
  Keep the icon, accessible name and hit area. `Fits` reserves the normal
  control strip before admitting optional content. Create one group with
  `NewToolbarGroup`. Use `Inline` in the toolbar and `OverflowRow` in the
  body so only one copy of the filters is active. Register each trigger
  with `group.Control(key, trigger)` using a stable key to move keyboard
  focus with it. Keep menu commands in their existing menus.

See the [workspace inventory](../../../../docs/contracts/desktop-workspace-contract.md#adaptive-layout)
for specialized content constraints.
