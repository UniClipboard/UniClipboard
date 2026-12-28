# 0077 · Desktop UI packages by feature

- 状态：已归档（2026-12-25）
- 落地：[Desktop runtime](../../architecture/desktop-runtime.md#window-ownership), [BoardUI contract](../../contracts/boardui-native-contract.md#scope-and-ownership)

## Context

The Desktop renderer already consumes application sessions through model
contracts. The main window and panel still share implementation types.
Changing navigation can reach into form drafts and preview resources.

## Choice

Keep main-window assembly in the root renderer. Give each workspace private
presentation state and explicit actions. Compose the independent Quick Panel
at the role entry. Reuse the presentation of history records per opening.
Use Go visibility and dependency checks to enforce the direction of imports.

## Alternatives

Moving files into directories while exporting a whole-window state object
would keep the same mutation paths. A global UI store would add another
lifetime alongside the existing window session. A second UI framework would
require replacing native controls and the existing visual evidence.

## Consequences

Keep native operations with the existing hosts and application rules with
their sessions. Deliver cross-page requests through the main window. Preserve
test discovery, notification scope, focus, retained controls and resource
release when a page changes. Public behavior and protocols stay unchanged.
