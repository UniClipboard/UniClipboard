Generate the end-user changelog for Unic {{PLATFORM}} {{IDENTITY}} ({{CHANNEL}}).

## Release context

- Platform: {{PLATFORM}}
- Product scope: {{PLATFORM_SCOPE}}
- Target version: {{VERSION}} (build {{BUILD_NUMBER}}, identity: {{IDENTITY}})
- Comparison baseline: {{PREVIOUS_VERSION}} (ref: {{PREVIOUS_TAG}})
- Allowed commit range: {{RANGE_EXPRESSION}} on the current release branch
- Release channel: {{CHANNEL}}
- Prerelease: {{IS_PRERELEASE}}
- Release date: {{RELEASE_DATE}}

## Scope rules

- This is an end-user update log, not a developer changelog.
- Only include user-visible changes introduced inside the allowed commit range (`{{RANGE_EXPRESSION}}`) that affect `{{PLATFORM}}`.
- Do not include changes that only affect other platforms unless they directly change `{{PLATFORM}}` user experience.
- For prereleases (`alpha`), summarize only the delta from `{{PREVIOUS_TAG}}` to `HEAD`.
- For `stable` releases, summarize only the allowed commit range (`{{RANGE_EXPRESSION}}`).

## Evidence gathering

- Run `git log --format='%H %s' {{RANGE_EXPRESSION}}` to collect candidate commits.
- Inspect touched files or commit diffs (`git show --stat <sha>`) when commit titles are ambiguous. Use the commit that introduced the change as evidence for the bullet.
- Use the skeleton files at `{{CHANGELOG_EN}}` and `{{CHANGELOG_ZH}}` as the structural starting point and replace every placeholder comment.

## Writing rules

- Keep only `### Features` and `### Fixes` (plus `### Breaking Changes` only if there is a verified user-facing breaking change). Omit empty sections.
- Every bullet must describe something a normal user can notice, in one clear sentence of plain language.
- End each sourced bullet with ` (commit <full SHA>)` in both languages. Use the same source commit for the same change. The release tool resolves the PR from that commit. Omit PR numbers and links from the draft.
- Merge multiple commits from one PR into a single user-facing bullet per section.
- Do not mention internal tooling, observability, logging, refactors, CI, tests, dependencies, architecture work, or naming cleanup unless directly user-visible.
- Avoid implementation terms such as protocol names, internal module names, algorithm names, framework internals, or state-management details.
- Do not guess. If you cannot verify the user impact from the allowed commit range, leave it out.
- If there are no user-visible changes for `{{PLATFORM}}` in the commit range, include a single concise maintenance bullet under `### Fixes` noting general stability improvements.
- Chinese copy must use natural, idiomatic Simplified Chinese UI terminology rather than literal word-for-word translation.
- For Desktop and Android, keep each Markdown changelog body within 4,000 UTF-16 code units.
- For Android and iOS, use plain text in bullets. The updater and TestFlight display these bullets as text.
- For iOS, keep each Markdown changelog body within 4,000 UTF-8 bytes.
- For the Chinese changelog, use `### 新功能`, `### 修复`, and `### 破坏性变更` as the corresponding headings.

## Required file outputs

1. Update `{{CHANGELOG_EN}}` in English, keeping the exact first line heading:
   `## {{IDENTITY}} ({{PLATFORM}}) - {{RELEASE_DATE}}`
2. Update `{{CHANGELOG_ZH}}` in Simplified Chinese, keeping the exact first line heading:
   `## {{IDENTITY}} ({{PLATFORM}}) - {{RELEASE_DATE}}`
3. Only modify `{{CHANGELOG_EN}}` and `{{CHANGELOG_ZH}}`.
4. Remove all HTML comments (`<!-- ... -->`) before finishing.
