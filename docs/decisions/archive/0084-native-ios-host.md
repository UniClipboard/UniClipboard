# 0084 · Native iOS application

- 状态：已归档（2026-12-31）
- 落地：[Native iOS application](../../architecture/overview.md#native-ios-application), [Mobile candidates](../../architecture/releases.md#mobile-candidates)
- Date — 2026-12-31

Swift now owns development and distribution builds. Expo targets Android only.
An archived binary is retained for upgrade comparisons. Physical acceptance
remains part of release verification.

## Context

Decision 0031 established the in-process mobile binding. The iOS keyboard,
Share Extension and Live Activity already run as Swift targets. iOS now needs
a separately buildable application that can use those targets and open the
same profile without a JavaScript runtime.

## Decision

Own the SwiftUI application and its Xcode project in `app/ios`. Use UIKit
for system controllers. Keep Expo for Android. Use archived iOS binaries for comparisons.

Keep one implementation of profile ownership, platform capabilities,
pasteboard admission, keyboard snapshots and background shutdown. Compile
the existing Swift host sources directly in the native app. Each frontend
owns its presentation state. The Go Engine owns storage, trust, routing,
delivery and migration through the existing mobile binding.

Keep the same development identity and the production identity at their
respective boundaries. Update an installation in place. Preserve the user’s
decisions about automatic capture and application before enabling observers.
Keep the legacy profile discovery and keychain access boundaries.

## Alternatives and trade-offs

A SwiftUI view hosted in Expo keeps one presentation store but does not
exercise independent launch, shutdown or packaging. A second Engine host
would introduce another implementation of the same high-risk lifecycle.
Shared test flows keep the previous binary available as a reference.
The native frontend introduces a second implementation of mobile UI behavior.
Verify it on the same observable workflows before release.

## Cutover criteria

Exercise the current mobile scenarios, all supported localizations, iPad,
physical clipboard and extension transitions, explicit approvals, accounts,
interrupted upgrades and delivery. Compare signed products and performance
at feature parity. The native project owns distribution. Keep publication separate from the build cutover.
