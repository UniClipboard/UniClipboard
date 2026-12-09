# Expo mobile shell

Read [README.md](README.md), [Expo React Native guidelines](../../docs/guidelines/expo-development.md), and the
[repository architecture](../../docs/architecture/overview.md) before changes.

- This is one Expo application for Android and iOS. Do not place its generated
  native projects in the sibling `app/ios` or `app/android` directories.
- Native builds integrate the Go Engine via `modules/unic-engine`
  (`bindings/mobile`). The Android `:sync` process owns the Engine and sync
  settings. The Android Expo module uses the private Binder bridge. iOS embeds
  the Engine in its native host. Demo and production share one UI tree and swap
  only the internal `UnicEngineRuntime` (`src/engine/nativeRuntime.ts` vs
  `src/engine/demoRuntime.ts`, selected via `EXPO_PUBLIC_UNIC_RUNTIME=demo` or
  non-production JS-only runs). Production builds (`UNIC_MOBILE_VARIANT=production`)
  strip the demo runtime via `metro.config.js` and enforce this in `npm run verify`.
- Keep `app/expo/package.json` `dependencies` and `devDependencies` pinned to the
  accepted Expo 57 versions and retain the mandatory navigation patches.
- Reuse existing components in `src/components/ui` and platform settings rows.
  Shared UI must not branch on `Platform.OS`. Use platform-resolved files for
  substantial differences. Keep identical screen composition shared.
- Keep iOS sheets outside animated sub-pages. Their stable parent owns state.
- Follow the [iOS root header layout](../../docs/architecture/overview.md#expo-mobile-client-and-in-process-engine) for root titles and page actions.
- Keep whole settings rows interactive. Use existing full-row components.
- Preserve locked Expo/UI/navigation versions and mandatory UI patches.
  Read the exact Expo 57 versioned documentation before changing SDK usage.
- Run `npm run verify` for bundle acceptance. Use native Maestro E2E for
  interaction acceptance. Produce a receipt and screenshots. Do not add unit
  tests after implementing code.
- Any mobile UI or interactive flow change requires local simulator/emulator
  screenshots or screen recordings attached to the PR via `gh pr comment --attach`
  per [pre-pr-mobile-ui-evidence](../../.agents/rules/pre-pr-mobile-ui-evidence.md)
  (GitHub workflows cannot record mobile UI).
- Do not claim native acceptance from TypeScript, prebuild or bundle checks.
- Keep documentation in English. Retain upstream license attribution.
