# No Migration for Unreleased Changes

Whenever development work involves changing an existing schema, storage layout, configuration format, wire protocol, API, persisted state, or file format that would normally call for a migration, you **MUST** first determine whether the affected content has already been released.

## Mandatory Release Check

Before designing or writing any migration logic, check whether the affected feature/format/schema has shipped in a published release (e.g., via git release tags, release history, or confirming with the user).

- **Unreleased, or only introduced/modified in the current branch or PR**:
  - **PROHIBITED**: Do **not** design, implement, or keep any migration flow, upgrade script, backward-compatibility shim, dual-read/dual-write path, legacy fallback, or transitional compatibility code.
  - **REQUIRED**: Perform a **clean-slate rebuild (完整推倒重做)** directly to the target design, replacing or removing obsolete code, tables, fields, configs, and tests cleanly.
- **Already released to users**:
  - Only when the affected structure or behavior has actually shipped in a release may you design and implement a migration or compatibility path.
- **Uncertain release status**:
  - Verify against release tags / git history (or ask the user) before assuming a migration is needed. Never default to adding a migration "just in case".

## Opt-Out

Only add a migration for unreleased work if the user explicitly instructs you to do so.
