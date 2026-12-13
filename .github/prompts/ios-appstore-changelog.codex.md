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
  - If repository tools are available, inspect `git log --oneline {{RANGE_EXPRESSION}}` and relevant commits for iOS user-facing changes after the latest build changelog. If a tool is unavailable, finish from the supplied changelog text.
- Exclude changes that only affect Desktop, CLI, or Android unless they directly change the iOS user experience.
- Exclude internal or developer-only items (Developer options / Smoothness Monitor, CI/CD, Xcode SDK bumps, refactors, telemetry, tests, dependencies).
- Do not guess or invent features not supported by the source changelogs or commit range.

## App Store formatting rules

- App Store Connect displays "What's New" as **plain text** (no Markdown rendering).
- Return the plain-text body for each locale. The workflow adds the metadata header.
  - **Never** include PR numbers such as `(#2660)` or `（#2660）`, commit hashes, or build numbers.
  - **Never** use Markdown headings (`#`, `##`, `###`), bold (`**`), italics, inline code backticks (`` ` ``), or fenced code blocks.
  - Start with a crisp 1-sentence overview highlighting the biggest value of v{{VERSION}}.
  - Group bullets cleanly using plain-text labels:
    - English (`en-US`) uses `What's New:` and `Improvements & Fixes:` with `• ` bullets. Omit empty sections.
    - Simplified Chinese (`zh-Hans`) uses `【新功能】` and `【优化与修复】` with `• ` bullets. Omit empty sections.
  - Use natural, idiomatic Simplified Chinese UI copy rather than literal translation.
  - Keep each file's body well within App Store Connect's 4,000-character limit (strictly <= 4,000 UTF-8 bytes and <= 4,000 UTF-16 code units).

## Required response

Return a JSON object with exactly two string fields, `en-US` and `zh-Hans`. Include only the release note bodies in those fields. Omit HTML comments and leave the checkout untouched.
