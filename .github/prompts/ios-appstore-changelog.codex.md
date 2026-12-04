Synthesize polished App Store "What's New" release notes for Unic iOS v{{VERSION}}.

## Release context

- Platform: iOS (App Store Connect production release)
- Target marketing version: v{{VERSION}}
- Previous iOS version baseline: {{PREVIOUS_VERSION}} (tag: {{PREVIOUS_TAG}})
- Full commit range since previous version: {{RANGE_EXPRESSION}}
- Release date: {{RELEASE_DATE}}
- Source per-build changelogs included in v{{VERSION}}:
{{BUILD_CHANGELOG_LIST}}

## Source per-build changelogs (reference)

{{BUILD_CHANGELOG_CONTENTS}}

## Synthesis rules (IMPORTANT — do NOT mechanically concatenate)

- Write cohesive, user-facing App Store release notes for end users upgrading from v{{PREVIOUS_VERSION}} to v{{VERSION}}.
- **Synthesize, deduplicate, and group by theme**:
  - If a feature was introduced in an earlier build of v{{VERSION}} and refined or fixed in later builds of v{{VERSION}}, merge them into one clear, natural description rather than listing intermediate alpha bugs.
  - Omit bugs that were introduced and fixed within the same v{{VERSION}} alpha cycle (users upgrading from v{{PREVIOUS_VERSION}} never experienced them).
  - Run `git log --oneline {{RANGE_EXPRESSION}}` and inspect `git show --stat <sha>` if needed to verify user impact or catch any iOS user-facing changes merged after the latest build changelog.
- Exclude changes that only affect Desktop, CLI, or Android unless they directly change the iOS user experience.
- Exclude internal or developer-only items (Developer options / Smoothness Monitor, CI/CD, Xcode SDK bumps, refactors, telemetry, tests, dependencies).
- Do not guess or invent features not supported by the source changelogs or commit range.

## App Store formatting rules

- App Store Connect displays "What's New" as **plain text** (no Markdown rendering).
- Keep the exact metadata header on line 1 (stripped automatically before uploading to App Store Connect):
  `## v{{VERSION}} (ios-appstore) - {{RELEASE_DATE}}`
- In the body (everything after line 1):
  - **Never** include PR numbers such as `(#2660)` or `（#2660）`, commit hashes, or build numbers.
  - **Never** use Markdown headings (`#`, `##`, `###`), bold (`**`), italics, inline code backticks (`` ` ``), or fenced code blocks.
  - Start with a crisp 1-sentence overview highlighting the biggest value of v{{VERSION}}.
  - Group bullets cleanly using plain-text labels:
    - English (`{{CHANGELOG_EN}}`): `What's New:` and `Improvements & Fixes:` (omit an empty section) with `• ` bullets.
    - Simplified Chinese (`{{CHANGELOG_ZH}}`): `【新功能】` and `【优化与修复】` (omit an empty section) with `• ` bullets.
  - Use natural, idiomatic Simplified Chinese UI copy rather than literal translation.
  - Keep each file's body well within App Store Connect's 4,000-character limit (strictly <= 4,000 UTF-8 bytes and <= 4,000 UTF-16 code units).

## Required file outputs

1. Rewrite `{{CHANGELOG_EN}}` in English, keeping line 1 exact:
   `## v{{VERSION}} (ios-appstore) - {{RELEASE_DATE}}`
2. Rewrite `{{CHANGELOG_ZH}}` in Simplified Chinese, keeping line 1 exact:
   `## v{{VERSION}} (ios-appstore) - {{RELEASE_DATE}}`
3. Only modify `{{CHANGELOG_EN}}` and `{{CHANGELOG_ZH}}`.
4. Remove all HTML comments (`<!-- ... -->`) before finishing.
