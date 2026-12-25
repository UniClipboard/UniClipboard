# Unic mobile application

This directory owns the shared Android and iOS Expo application. It imports the
mobile presentation from [UniClipboard/UniClip](https://github.com/UniClipboard/UniClip)
commit `ac90f94805a9f2003f6e319aa84484cf0bd615c9`.
The original MIT notice is retained in [LICENSE](LICENSE).
The [source manifest](migration-source.json) records upstream file hashes and
which files were adapted during migration.

## Scope

- Original platform navigation: iOS Liquid Glass floating tabs with scroll-down minimize and staggered add-action pills, and Android floating tabs/rail.
- Original history cards, list/compact layouts, search, filters, multi-selection,
  context menus, word selection, phone detail pages and tablet workspace.
- Original theme, translations, onboarding artwork and platform UI components.
- Interface languages: Simplified Chinese, English, Russian, Brazilian Portuguese,
  and German. The language setting applies immediately; system preference uses the
  first supported device language.
- Go Engine integration via `modules/unic-engine` (wrapping
  `bindings/mobile` as `UnicCore.xcframework` on iOS and `unic-engine.aar` on
  Android) and `src/engine/`, including native iOS/Android first-install and
  offline v1 migration setup (`src/screens/setup/`), SQLite-backed history,
  pairing with mandatory fingerprint approval, text/file commits and Settings >
  Storage v1 migration.
- Unified production & demo UI backed by a swappable `UnicEngineRuntime`
  (`src/engine/runtime.ts`): production runs against the native Go Engine
  (`src/engine/nativeRuntime.ts`), while demo mode (`EXPO_PUBLIC_UNIC_RUNTIME=demo`,
  native dev-app launch overrides `UNIC_RUNTIME=demo` / `UNIC_DEMO_*`,
  or non-production JS-only runs without native `UnicEngine`) swaps in an
  in-memory runtime (`src/engine/demoRuntime.ts`) hydrated from the shared
  iOS/Android JSON seed (`src/engine/demoSeed.default.json`) and declarative
  scene registry (`src/engine/demoScenes.json`, overridable via
  `UNIC_DEMO_SCENE`, `UNIC_DEMO_SEED_JSON`, `UNIC_DEMO_SEED_B64`, or
  `applyDemoScene(...)` / `resetDemoRuntime(...)`)
  driving the exact same production screens, stores, and event pipeline.
  Production release bundles (`UNIC_MOBILE_VARIANT=production`) strip the demo
  runtime, scene registry, and JSON seeds at bundle time via `metro.config.js`
  (absolute-path redirect to `demoRuntimeLoader.prod.ts`), enforced by
  `scripts/verify-shell.mjs`. Native launch config reading
  (`UnicEngine.getDemoLaunchConfig`) is additionally restricted to the isolated
  development app IDs (`app.uniclipboard.UniClipboard.dev` / `app.uniclipboard.android.dev`)
  and returns `null` in Store builds.

## Development

Use Node from `.nvmrc` and npm 10. Run commands from this directory:

```sh
nvm use
npm ci
npm start
```

Run the unified production UI against the in-memory demo runtime (works in both
native Simulator/Emulator builds and JS-only runs, ideal for UI verification):

```sh
npm run start:demo
npm run ios:demo -- --device <device-id>
npm run android:demo -- --device <device-id>
# Optional: EXPO_PUBLIC_UNIC_DEMO_STAGE=main|onboarding|setup
#           EXPO_PUBLIC_UNIC_DEMO_SCENE=<scene-id>
#           EXPO_PUBLIC_UNIC_DEMO_LANGUAGE=zh-CN|en|de|ru|pt-BR
#           EXPO_PUBLIC_UNIC_DEMO_THEME=light|dark|auto
```

### Demo scenes and PR screenshot capture

Declarative mobile UI scenes live in `src/engine/demoScenes.json` (typed in
`src/engine/demoScenes.ts`) and cover transient approval/share sheets, tabs,
settings sub-pages, onboarding, and migration flows without editing production
UI components or invoking external URL schemes.

List available scenes and capture clean PNG screenshots directly from an iOS
Simulator and/or Android Emulator (physical Android devices are refused by
default):

```sh
# List built-in declarative scenes (add --json for machine-readable output)
npm run scenes:list

# Capture transient approval scenes on iOS Simulator (zh-CN light + en dark)
# Outputs default to <repo>/.artifacts/mobile-demo-scenes/<timestamp> (gitignored)
npm run scenes:capture -- \
  --platform ios \
  --scene lan-approval-new,lan-approval-trusted,lan-approval-waiting \
  --language zh-CN,en --theme light,dark

# Capture on Android Emulator (pass --build on first run to compile/install the dev shell)
npm run scenes:capture -- \
  --platform android --build \
  --scene lan-approval-new,lan-approval-trusted,lan-approval-waiting

# Capture a full category or inject an ad-hoc UTF-8 JSON seed patch
npm run scenes:capture -- --platform both --category approval
npm run scenes:capture -- --platform ios --scene lan-approval-new \
  --seed-file ../../.artifacts/custom-seed.json --language de --theme dark
```

How scene launch overrides are delivered without URL schemes:
- **iOS Simulator**: `xcrun simctl launch --terminate-running-process` passes
  `SIMCTL_CHILD_UNIC_RUNTIME=demo` and `SIMCTL_CHILD_UNIC_DEMO_*` (`SCENE`,
  `STAGE`, `LANGUAGE`, `THEME`, `TAB`, `SETTINGS_SECTION`, `SEED_B64`) plus
  `-AppleLanguages`, read synchronously via `UnicEngine.getDemoLaunchConfig()`
  only when `CFBundleIdentifier == "app.uniclipboard.UniClipboard.dev"`.
- **Android Emulator**: `adb shell am force-stop` + `am start -W --es UNIC_*`
  passes the same keys as Intent extras (with custom seeds encoded as UTF-8
  base64 via `UNIC_DEMO_SEED_B64`), read synchronously only when
  `packageName == "app.uniclipboard.android.dev"`.
- **Adding a new scene**: add a declarative entry under `scenes` in
  `src/engine/demoScenes.json` (reusing `DemoSeedDocument` fields such as
  `stage`, `devices`, `incoming_shares`, `setup_source`, `capabilities`, and
  `ui: { tab, settings_section, language, theme, dismissed_approval_device_ids }`).
  Then verify with `npm run scenes:capture -- --platform both --scene <new-id>`
  and `npm run verify`.

Each capture run validates PNG headers/dimensions, writes a `manifest.json`
with SHA-256 digests, and prints a ready-to-paste `gh pr edit --attach`
command for PR visual evidence.

The default history includes PNG, JPEG, TIFF, GIF, WebP, HEIC, HEIF, and BMP
samples. It includes an offset GIF frame and a wide WebP. Each entry keeps the
source filename, MIME type, and byte size. The demo uses static previews,
including PNG first frames for the animated samples.

Build native Go bindings (`UnicCore.xcframework` + `unic-engine.aar`) and run on a device/simulator:

```sh
npm run build:engine
npm run ios -- --device <device-id>
npm run android -- --device <device-id>
```

`npm run prebuild` generates the ignored `ios/` and `android/` directories under
this directory. The sibling `app/ios` and `app/android` directories are not build
inputs. The development app uses `app.uniclipboard.UniClipboard.dev` on iOS
and `app.uniclipboard.android.dev` on Android. Both use the same cat icon on a turquoise background.
Production builds keep the black and white icon. The iOS Share Extension (`.Share`) and Keyboard
Extension (`.Keyboard`) link the app-embedded `UnicCore.framework` and acquire
the same profile exclusively while visible. Share uses a native picker and
waits for per-device delivery receipts. Both extensions use the separate
`group.app.uniclipboard.UniClipboard.dev` App Group
(`Library/Application Support/unic-v2/`, `incoming-share/`, and `keyboard-bridge/`
subdirectories). The [iOS development signing checks](../ios/README.md#development-builds)
cover the host, all three extensions and multicast authorization. Development
and production use separate storage.

Android builds require Android 11 (API 30) or newer. The source config plugin
sets this minimum for each Android prebuild. This policy uses the Android OS
version's release year, starting in 2020; device launch year does not change it.

For Store builds set `UNIC_MOBILE_VARIANT=production` and set
`UNIC_MOBILE_RELEASE_PLATFORM` to `ios` or `android` for both binding
generation and Expo prebuild. The production variant uses the existing application identifiers and the selected platform's independent version and build number from `release/products.toml`. Expo resolves that metadata with Python 3.11 or later. The production iOS application includes both `group.app.uniclipboard.UniClipboard.incoming-share` (shared with its `.Share` and `.Keyboard` extensions) and `group.app.uniclipboard.UniClipboard` (read-only discovery and automatic offline import of legacy mobile Expo SQLite `Databases/uniclipboard.db` and `payloads/`). The Android production prebuild emits an unsigned Release configuration for the Store signing workflow. The default development prebuild keeps its existing debug signing and isolated identifiers.

The source's pinned `react-native-screens` search-tab and animation patches remain
mandatory. `npm ci` applies them and fails on a dependency mismatch. The two
Xcode 27 plugins retain the source's Scene lifecycle and Pod deployment-target
adaptation. `expo-system-ui` enables Android theme handling.

### Development builds in multiple worktrees

Run `npm ci` in each new checkout. Build only the bindings you need from
`app/expo`. Use the same ABI selection in every checkout you want to compare.

```sh
UNIC_MOBILE_RELEASE_PLATFORM=ios npm run build:engine
UNIC_MOBILE_RELEASE_PLATFORM=android UNIC_ANDROID_ABI_TARGETS=android/arm64 npm run build:engine
```

Each binding cache lookup prints a hit or miss. On macOS, the user cache
lives in `~/Library/Caches/UniClipboard/bindings`. Set
`UNIC_MOBILE_CACHE_DIR` to an empty private directory for a controlled run.
Keep it outside the worktrees. A hit restores independent copies of the
XCFramework or the AAR and its source JAR. Each miss builds in a private
directory. After publishing, the cache keeps the four most recent entries
per platform and skips entries still in use. A worktree has one output
path per platform. Use separate worktrees for simultaneous app builds.
Production builds, builds without Python 3 and builds with custom `GOFLAGS`
other than `-trimpath` and `-mod=readonly` bypass the cache. Run
`npm run build:engine -- --no-cache` to force a rebuild.

`make run-ios`, `npm run ios`, the demo command and the iOS scene builder use
[the Xcode compilation cache settings](ios-cache.xcconfig). The Expo commands
respect an existing `XCODE_XCCONFIG_FILE` and use Xcode's default build
location. Keep each checkout's `DerivedData`, `Pods`, `node_modules` and
Gradle build directories separate. The settings enable Swift and Clang
path mapping on Xcode 27. For a manual simulator build,
pass `-xcconfig "$PWD/ios-cache.xcconfig"` from `app/expo`. Add
`COMPILATION_CACHE_ENABLE_DIAGNOSTIC_REMARKS=YES` to inspect hits and misses.
Use `--build-cache --info` with Gradle and count `FROM-CACHE` separately
from incremental `UP-TO-DATE` tasks.

## Android process ownership

The private `:sync` process hosts the Go Engine, the optional foreground
service, boot recovery, and background clipboard access. The Expo process
binds to the Engine through an app-private Binder interface. With the
foreground sync service running, stopping the Activity releases the Expo
surface and React instance. When the Activity stays stopped and the UI has
no pending work, the UI process exits. Reopening the app binds to the running
Engine and loads its history and transfer state.

## Live settings and media

Settings read the active Engine revision and persist changes to the current
profile. Storage shows managed file-cache usage and allows changes to the
application storage budget and cross-network file transfer limit. It also
clears local image previews and opens v1 migration. Clipboard access shows
the host's effective abilities and the restrictions reported by the Engine.

Send files to paired devices from the ordinary Send To sheet. If a picked file
exceeds the cross-network limit and has no selected target, the app saves it to
history and opens Send To for that history item. The Engine picks the eligible
transfer route. The existing transfer progress surfaces show LAN Direct when that
route is active.

History details can save a single image or video to the system photo library when
its media MIME is available. Image files also retain the Save file action, and
other files use the system document picker. History details can open HTTP(S)
links and invoke the system share sheet. The plus menu opens the platform
camera, photo picker or document picker. The directory viewer lists up to 200
entries.

Run the [settings and media process E2E](../../docs/exec/0031-mobile-m2-receipt.md)
against a disposable profile before native interaction acceptance.

First-run onboarding asks whether to share usage data and diagnostics. Uploads
stay disabled until the user opts in, and Settings > Privacy can change the
saved choice. Settings > Diagnostic logs also exposes this preference and
shares up to 64 already-redacted JSON log records from the current process.
A build without deployment metadata reports upload as unavailable.
See the [observability architecture](../../docs/architecture/observability.md).

## Bundle acceptance

```sh
npm run verify
shasum -a 256 -c dist/verification/ios.sha256
shasum -a 256 -c dist/verification/android.sha256
```

The command checks integration boundaries, TypeScript, navigation patches,
[nearby refresh recordings](designspec/refresh/README.md), Expo prebuild
without native dependency installation, and both real Metro/Hermes bundles.
It writes logs, source identity, bundle module counts and checksums to
`dist/verification/`. Both bundle directories include source maps. The CI workflow
runs the same command and uploads its artifacts. This is bundle acceptance, not
native build, visual or interaction acceptance.

## Native UI E2E

The [E2E guide](e2e/README.md) describes the native `@e2e-dev/mobile` flows and artifact
receipt. Native builds and native UI execution are separate from bundle
acceptance. Do not count an unexecuted flow as passing.

See the [migration receipt](../../docs/exec/expo-ui-shell.md),
[mobile Engine integration receipt](../../docs/exec/0031-mobile-engine-integration.md) and
[repository architecture](../../docs/architecture/overview.md).
