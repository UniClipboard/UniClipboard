# unic iOS

The mobile UI is shared with the other mobile platform in
[`app/expo`](../expo/README.md). This directory contains platform guidance only.
Do not create a separate native application here. Expo generates its native
project under `app/expo/ios`.

## Development builds

Use the default Expo test variant for development on devices and Simulator.
The development icon shows a calico pixel cat on mint green. The production
icon shows a white cat on black. The Xcode Release configuration also uses
the development identity when
`UNIC_MOBILE_VARIANT=test`. Regenerate the iOS project and install Pods after
changing variants or updating an older checkout.

The shared Go Engine publishes through native Bonjour in the app and
extensions. The registered Swift browser resolves the same anonymous
service records on the selected interface.

1. Build the [native Expo app](../expo/README.md) with
   `UNIC_MOBILE_RELEASE_PLATFORM=ios` and `EXPO_PUBLIC_UNIC_RUNTIME=native`.
2. Check the built app's `CFBundleIdentifier` against
   `app.uniclipboard.UniClipboard.dev`. The three extensions append
   `.Share`, `.Keyboard` and `.LiveActivity`.
3. On a physical device, verify the app signature and embedded profile both
   include `com.apple.developer.networking.multicast`. Verify the app, Share
   and Keyboard all have `group.app.uniclipboard.UniClipboard.dev`.
   Stop if the signing team cannot provision these capabilities.
4. Install and launch the development bundle by identifier. For nearby
   discovery, open Add Device on both devices and compare each local label
   with the other device's list. Local Network permission alone cannot
   authorize raw multicast.

## Production builds

In-process Go Engine integration (`UnicCore.xcframework`, packaged as a shared
dynamic framework) lives in the Expo Local Module `app/expo/modules/unic-engine/ios`,
following the [Engine contract](../../docs/contracts/engine-contract.md) and
reporting iOS clipboard/background/Keychain capabilities honestly. The production
app, Share Extension (`.Share`) and Keyboard Extension (`.Keyboard`) link the
one app-embedded `UnicCore.framework`. The extensions acquire the initialized
profile exclusively while visible. Share sends to explicitly selected devices
without launching the app. Its optional handoff publishes only unsaved items.
All three use the `group.<bundleID>.incoming-share`
App Group (`Library/Application Support/unic-v2/`, `incoming-share/`, and
`keyboard-bridge/` subdirectories). The
[iOS candidate workflow](../../docs/architecture/releases.md#mobile-candidates)
requires distribution profiles for the app, Share, Keyboard and Live Activity targets. Provisioning
and Store acceptance require production credentials.
