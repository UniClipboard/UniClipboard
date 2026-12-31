# Unic for Android

The [iOS application](../ios/README.md) has a separate Xcode project.
The Android Expo application in this directory imports the
mobile presentation from [UniClipboard/UniClip](https://github.com/UniClipboard/UniClip)
commit `ac90f94805a9f2003f6e319aa84484cf0bd615c9`.
The original MIT notice is retained in [LICENSE](LICENSE).
The [source manifest](migration-source.json) records upstream file hashes and
which files were adapted during migration. Historical iOS entries document
upstream provenance. They are not build inputs.

## Scope

- Android floating tabs and navigation rail.
- Original history cards, list/compact layouts, search, filters, multi-selection,
  context menus, word selection, phone detail pages and tablet workspace.
- Original theme, translations, onboarding artwork and platform UI components.
- Interface languages: Simplified Chinese, English, Russian, Brazilian Portuguese,
  and German. The language setting applies immediately; system preference uses the
  first supported device language.
- Go Engine integration via `modules/unic-engine` (wrapping
  `bindings/mobile` as `unic-engine.aar`) and `src/engine/`, including first-install and
  offline v1 migration setup (`src/screens/setup/`), SQLite-backed history,
  pairing with mandatory fingerprint approval, text/file commits and Settings >
  Storage v1 migration.
- Unified production & demo UI backed by a swappable `UnicEngineRuntime`
  (`src/engine/runtime.ts`): production runs against the native Go Engine
  (`src/engine/nativeRuntime.ts`), while demo mode (`EXPO_PUBLIC_UNIC_RUNTIME=demo`,
  native dev-app launch overrides `UNIC_RUNTIME=demo` / `UNIC_DEMO_*`,
  or non-production JS-only runs without native `UnicEngine`) swaps in an
  in-memory runtime (`src/engine/demoRuntime.ts`) hydrated from the shared
  Android JSON seed (`src/engine/demoSeed.default.json`) and declarative
  scene registry (`src/engine/demoScenes.json`, overridable via
  `UNIC_DEMO_SCENE`, `UNIC_DEMO_SEED_JSON`, `UNIC_DEMO_SEED_B64`, or
  `applyDemoScene(...)` / `resetDemoRuntime(...)`)
  driving the exact same production screens, stores, and event pipeline.
  Production release bundles (`UNIC_MOBILE_VARIANT=production`) strip the demo
  runtime, scene registry, and JSON seeds at bundle time via `metro.config.js`
  (absolute-path redirect to `demoRuntimeLoader.prod.ts`), enforced by
  `scripts/verify-shell.mjs`. Native launch config reading
  (`UnicEngine.getDemoLaunchConfig`) is additionally restricted to the isolated
  development app ID (`app.uniclipboard.android.dev`)
  and returns `null` in Store builds.

## Development

Use the Node version in `../.nvmrc`, Android SDK 36, JDK 17 and the NDK version
in [the mobile workflow](../../.github/workflows/mobile-native.yml).
From this directory run the following commands.

```sh
npm ci
UNIC_MOBILE_RELEASE_PLATFORM=android npm run build:engine
npm run prebuild
npm run android
```

Use `npm run android:demo` for the isolated demo. The production variant
requires `UNIC_MOBILE_RELEASE_PLATFORM=android` and `UNIC_MOBILE_VARIANT=production`.
The [release manifest](../../release/products.toml) owns the package identity and version.

### Demo scenes and PR screenshot capture

List the available seeds and collect emulator screenshots. Keep UI evidence
in the ignored repository directory `.artifacts/mobile-demo-scenes`.

```sh
npm run scenes:list
npm run scenes:capture -- --platform android --build --scene lan-approval-new --language zh-CN,en --theme light,dark
```

Use the [native simulator flows](../ios/README.md#simulator-acceptance) for current iOS evidence.
The scene script only targets Android.

### Development builds in multiple worktrees

Run `npm ci` in each new checkout. Build only the bindings you need from
`app/expo`. Use the same ABI selection in every checkout you want to compare.

```sh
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
shasum -a 256 -c dist/verification/android.sha256
```

The command checks integration boundaries, TypeScript, mobile design checks,
[nearby refresh recordings](designspec/refresh/README.md), Expo prebuild
without native dependency installation, and the Android Metro/Hermes bundle.
It writes logs, source identity, bundle module counts and checksums to
`dist/verification/`. The bundle directory includes source maps. The CI workflow
runs the same command and uploads its artifacts. This is bundle acceptance, not
native build, visual or interaction acceptance.

## Native UI E2E

The [E2E guide](../mobile/e2e/README.md) describes the native `@e2e-dev/mobile` flows and artifact
receipt. Native builds and native UI execution are separate from bundle
acceptance. Do not count an unexecuted flow as passing.

See the [migration receipt](../../docs/exec/expo-ui-shell.md),
[mobile Engine integration receipt](../../docs/exec/0031-mobile-engine-integration.md) and
[repository architecture](../../docs/architecture/overview.md).
