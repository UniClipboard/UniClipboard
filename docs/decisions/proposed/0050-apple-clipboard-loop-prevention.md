# 0050 · Apple clipboard loop prevention

- Status: Accepted.
- Scope: macOS clipboard host, iOS app and keyboard host, and Engine clipboard observation.

## Context

An ordinary system clipboard write can enter both UniClipboard and Apple
Universal Clipboard. A received item can return over Universal Clipboard
after the destination applies it. Reformatting can turn the return into a new
UniClipboard submission. A content-based suppression window also discards
intentional new copies with the same content.

## Decision

Use Apple's local-device-only options for the host writes that apply received
content. Use the same write path when restoring history. This removes the
Universal Clipboard edge from an automatic round trip while leaving ordinary
copies in other apps available to Apple.

Bind write confirmation to the native clipboard snapshot. Use an opaque native
copy identity within an observation epoch when the host can substantiate one.
Let a distinct observed copy pass the ordinary sync policy even when its bytes
are equal. Preserve readable snapshots of uncertain writes using local history
policy and skip dispatch. Reuse the existing application ticket, read-back
baseline, and receive deduplication. Keep native identities local to the adapter
protocol and Engine.

One original user copy can reach both systems independently. Identical content
from the two paths provides no common copy identity. A mixed-version device
pair is outside the Apple write-isolation guarantee.
