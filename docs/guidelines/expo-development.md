# Expo React Native Development Guidelines & Pitfalls

This guide consolidates recurring rules and pitfalls for the mobile application under [`app/expo/`](../../app/expo/README.md) (Expo 57, React Native 0.86, TypeScript `strict: true`, and the in-process Go Engine bridge `modules/unic-engine`).

It serves as **Layer 2 (Permanent Standards)** for mobile in `unic`'s three-layer knowledge loop: mobile lessons in [LESSONS.md](../../LESSONS.md) that reach `Seen ≥ 3×` across 3 distinct dates promote here; rules here that are still repeatedly missed harden into **Layer 3** checks (`app/expo/scripts/verify-shell.mjs`, TypeScript strict checks, `tools/docscheck`, or native `@e2e-dev/mobile` E2E).

## 1. Single Expo App & Pinned Dependencies

- **Keep one unified Expo app**: `app/expo/` owns both Android and iOS. Never place generated native projects (`ios/`, `android/`) in the sibling `app/ios/` or `app/android/` guidance directories.
- **Keep Expo 57 dependencies and patches pinned**: Preserve the exact pinned versions in [`app/expo/package.json`](../../app/expo/package.json) (`expo`, `@expo/ui`, `react-native`, `@react-navigation/*`, `react-native-screens`, `react-native-reanimated`) and retain the mandatory `postinstall` patches (`patch-apple-targets`, `patch-react-native-screens-*`). Read the exact Expo 57 versioned documentation before changing SDK usage.
- **No unrequested migrations for unreleased changes**: Do not keep dual-read/dual-write state or fallback shims for unreleased mobile schema, storage, or UI changes (see [no-migration-for-unreleased-changes](../../.agents/rules/no-migration-for-unreleased-changes.md)).

## 2. Go Engine Bridge & Native Process Ownership

- **Respect platform Engine ownership**:
  - **Android**: The `:sync` process owns the Go Engine and sync settings; the Expo module communicates through the private Binder bridge. Keep UI memory release safe while background sync stays active.
  - **iOS**: The native host embeds the Go Engine in-process via `bindings/mobile`. Always release Engine resources cleanly before suspension.
- **Unified UI with swappable `UnicEngineRuntime`**: Demo and production render the exact same screens and stores without UI-level demo branches. `src/engine/nativeModule.ts` selects between `nativeRuntime` (real Go Engine) and the in-memory `demoRuntime` via `demoRuntimeLoader` (`EXPO_PUBLIC_UNIC_RUNTIME=demo`, native dev-app launch overrides `UNIC_RUNTIME=demo` / `UNIC_DEMO_*` read through `UnicEngine.getDemoLaunchConfig()`, or non-production JS-only runs). Declarative scenes live in `src/engine/demoScenes.json` (plus `demoLaunchConfig.ts` and `demoFixtures.ts`) so transient sheets, tabs, settings sub-pages, locales, and themes can be previewed without touching production UI screens or invoking URL schemes. Production builds (`UNIC_MOBILE_VARIANT=production`) redirect `demoRuntimeLoader` by resolved absolute path in `metro.config.js` to `demoRuntimeLoader.prod.ts` so all demo runtime, scene registry, and seed files are stripped from release bundles, enforced by `scripts/verify-shell.mjs`; native `getDemoLaunchConfig` is separately gated to the isolated dev app IDs (`app.uniclipboard.UniClipboard.dev` / `app.uniclipboard.android.dev`).
- **Android network interface snapshots**: Register the Java network interface provider (including `ConnectivityManager` `LinkProperties`) before starting the Engine, because the Android sandbox restricts Go's direct interface enumeration.

## 3. Cross-Platform UI Composition & Platform Splitting

- **No `Platform.OS` branching in shared UI**: Reuse existing primitives in `app/expo/src/components/ui` and full-row settings components. For substantial iOS vs Android differences, use platform-resolved files (`.ios.tsx` / `.android.tsx`) while keeping identical screen composition shared.
- **Keep iOS sheets outside animated sub-pages**: Mount iOS sheets from a stable parent that owns sheet state so navigation transitions do not detach or corrupt sheet presentation.
- **Follow platform header and row ergonomics**: Match the [iOS root header layout](../architecture/overview.md#expo-mobile-client-and-in-process-engine) for root titles and page actions, and keep whole settings rows interactive using existing full-row components.
- **Clean up replaced UI in the same change**: Remove unused components, hooks, styles, and state fields in the same commit when replacing a layout or interaction flow.

## 4. Lifecycle, Clipboard Safety & Media Fidelity

- **Prevent clipboard writeback loops**: Guard programmatic clipboard writes against re-triggering local capture, and recover foreground clipboard reads safely after app resume.
- **Release screen-owned work on close/unmount**: Cancel pending input, timers,
  and subscriptions when a sheet or screen closes. Keep submitted Send To
  transfers in app-owned tracking until they finish or the user cancels them.
- **Validate targets before broadcasting**: Reject unpaired or invalid shortcut/intent target devices explicitly instead of silently falling back to broadcast.
- **Preserve original images**: Keep original image payloads intact on import and sync without unintended re-encoding or lossy downscaling.
- **Zero secret leakage**: Never log clipboard content, pairing tickets, credentials, or device addresses in JS console logs, native logs, or diagnostics.

## 5. TypeScript, Lists & Localization

- **Strict TypeScript (`tsc --noEmit`)**: `app/expo/tsconfig.json` enforces `strict: true` with the `@/*` → `src/*` alias. Avoid `any` casts and unchecked optional chains that hide bridge contract mismatches.
- **List performance**: Use `@shopify/flash-list` for large history lists and keep render items lightweight and stable.
- **Localization**: Route user-facing strings through `i18next` / `react-i18next` using natural platform terminology rather than literal translations.

## 6. Verification & Acceptance Discipline

[Mobile build and acceptance](../../.github/workflows/check-expo.yml) runs
for every ten PRs merged into `main`, weekly and on manual dispatch.
Linux PR checks provide no simulator or emulator evidence.

- **Required shell & type checks**:
  ```sh
  cd app/expo
  npm run type-check
  npm run verify
  ```
- **Android form and search acceptance**. Mount Compose fields inside a Compose `Host` when the parent is a React Native view. Verify the password field with real text input. For a shrinking result grid, check the matching card itself as well as the count. A card at its old position can disappear from the Android accessibility tree.
- **Declarative demo-scene PNG capture**: For deterministic mobile UI previews and static PR visual evidence (including transient approval/share sheets, tabs, settings sub-pages, locales, and themes) without modifying production screens, use `npm run scenes:list` and `npm run scenes:capture` (outputs default to gitignored `<repo>/.artifacts/mobile-demo-scenes/<timestamp>`, following [local-artifacts](../../.agents/rules/local-artifacts.md); see [`app/expo/README.md`](../../app/expo/README.md#demo-scenes-and-pr-screenshot-capture)). Keep `demoScenes.json` declarative and never add production UI branches solely for screenshot triggers.
- **Mobile E2E sessions**. Keep transient screens, including pending approval and partial migration, in one test. The driver can close the foreground app at the end of a CLI invocation. Use a fresh evidence directory and the [mobile runner](../../e2e/mobile/README.md) for every invocation.
- **Do not overclaim acceptance**: Never claim native iOS/Android acceptance from `tsc`, `expo prebuild`, or `npm run verify` alone. Native interaction changes require real simulator/emulator `@e2e-dev/mobile` E2E runs with a reproducible receipt and screenshots.
- **Follow mobile testing boundaries**: Per [`app/expo/AGENTS.md`](../../app/expo/AGENTS.md), do not add post-hoc unit tests after implementing code; rely on `npm run verify` for bundle acceptance and native `@e2e-dev/mobile` E2E for interaction acceptance.
