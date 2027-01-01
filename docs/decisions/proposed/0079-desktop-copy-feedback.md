# 0079 · Desktop copy feedback

- **Status** — Accepted for implementation. Native and memory acceptance remain open.
- **Date** — 2026-12-29
- **Scope** — Desktop on macOS, Windows and Linux
- **Request** — [Preview copied screenshots, #3588](https://github.com/UniClipboard/UniClipboard/issues/3588)
- **Targets** — [Desktop runtime](../../architecture/desktop-runtime.md), [Helper memory checks](../../architecture/desktop-benchmark.md#helper-ui-idle-memory-checks) and [local service contract](../../contracts/local-service-contract.md)

## Decision

Show optional, transient feedback for an eligible local clipboard copy.
Use the resident Helper and native drawing. Give Copy Feedback its own
Settings sidebar page. Keep system notifications and Action Cue settings
independent.

**Zero additional steady-state memory is a release requirement.** A single
display that permanently raises the idle footprint fails this requirement,
even if the next hundred displays cause no further growth.

## Why

Competing screenshot tools can put an unexpected image on the clipboard.
A preview lets the user check the actual result before pasting. For text
and files, a brief check mark confirms the copy without revealing content
or distracting the user on every copy.

Feedback confirms that the local adapter observed a new eligible copy.
It makes no claim about history persistence, sync, delivery or the source
application. Treat a screenshot as an image. A screenshot tool may publish a file URL together with image data.
Prefer the same-generation image for visual feedback, including the
bounded temporary-file case in the local service contract. Preserve
the file classification for history and transfers.

## Settings and presentation

Add **Settings → Copy Feedback** as a top-level sidebar destination. Store
its preferences under `desktop.copy_feedback.*`. Apply changes immediately.
Leave `desktop.cue.allow_local_copy` in charge of local action matching.

| Control | Proposed behavior |
| --- | --- |
| Enable copy feedback | Off by default. Turning it off cancels all pending work and closes the surface. |
| Position | Follow pointer by default, bottom right or bottom left. |
| Content types | Independent text, image and file switches, initially on behind the master switch. |
| Show image previews | Initially on behind the master switch. When off, skip thumbnail preparation and show generic confirmation. |
| Duration | Offer 2, 4 and 8 seconds. Default to 2 seconds for pointer thumbnails and 4 seconds for corner cards. The check mark has a fixed duration. |
| Try it | Use built-in text, image and file examples with the same renderer and cleanup rules. Never read or write the clipboard, create history or initiate sync. |

### Follow pointer

Keep the surface non-activating and fully click-through. Follow the
pointer only while visible. Select the work area under the pointer,
flip each axis independently near an edge and clamp the entire animation
including overshoot. Recalculate placement and scale on display changes.

| Content | Visual and timing |
| --- | --- |
| Text, files or unavailable image preview | Show only a 22 DIP green circle with a white check. Pop in over 136 ms, draw the stroke from 80 to 270 ms, hold until 612 ms and fade out by 850 ms. Omit labels, controls and progress bars. |
| Image | Fit the complete image within 88 × 72 DIP. Size the frame to the image and overlap its lower-right edge with the check badge. Scale from 32% to 104% in 150 ms about the corner nearest the pointer. Settle at 100% by 240 ms. Hold until the final 240 ms, then fade out. The default 2 seconds includes both transitions. |

With reduced motion, show the final static appearance for the same
duration. Never require a click to dismiss pointer feedback.

### Fixed corners

Show a non-activating card with a close control and a dismissal countdown.
Show character count for text, count and total size for files, or a
thumbnail and dimensions for images when available. Omit unknown fields,
text bodies and filenames. Pause the countdown while hovered or while
the user inspects the image. Only an explicit click opens a larger preview
of that same copy. Release it on close, replacement or disablement.

Where global pointer tracking is unavailable, as on some Wayland sessions,
use a supported fixed placement and preserve the user's preference. Keep
the compact, passive appearance for this fallback. Skip feedback if safe
placement is unavailable. When lightweight mode leaves only `unicd`
running, leave feedback inactive.

## Ownership and reuse

| Existing component | Responsibility |
| --- | --- |
| Desktop clipboard adapter in `unicd` | Determine copy eligibility once. Bind any preview to the observed snapshot before its lease ends. |
| Resident Helper | Reuse the existing event subscription and UI loop. Own one transient presentation and its lifetime. |
| [Action Cue](../../contracts/desktop-workspace-contract.md#action-cue) | Reuse suppression inputs and coordinate display in Helper. Keep action slots, shortcuts, transfer state and the interactive 44 DIP pill unchanged. |
| Quick Panel hold ring | Reuse the native bitmap, focus protection and pointer pass-through mechanisms. Support a rectangular image and independent positioning and scaling. |
| [Floating Stack](../../contracts/desktop-quick-panel-contract.md) | Share pointer placement and work-area calculations without launching the Stack process. |

System banners cannot provide the required pointer placement and timing.
Extending the Action Cue pill would couple a passive animation to action
expiry, hit testing and shortcut ownership. Share the underlying mechanisms
and keep the two presentations separate. Do not start a window process,
WebView or second clipboard watcher for feedback.

## Shared module boundaries

The source review uses main revision `c3bd3fe85`. Paths below are relative
to `app/desktop/internal`. The proposed names describe internal operations.
They do not extend the Engine SDK or the service protocol.

### Share positioning math with Floating Stack

`stackui/window/placement.go` already flips each axis and clamps the result.
The installed Helper excludes `stackui`, `cue`, BoardUI and mygo from its
dependency graph. Keep the guard in `app/desktop/e2e/acceptance_boundary_test.go`.
Stack already consumes `quickpanel.Point`, `Rect` and `Display`.

Move the flip and clamp calculation from `ResolveCursorStackPosition` into
`quickpanel/placement.go` beside the existing coordinate conversions.
Have Stack and copy feedback call that one function. Remove the old inline
calculation. It takes a pointer, a work rectangle, the maximum visible
extent, axis gaps and an edge margin in the same logical space. Return
the top-left point and the two chosen sides. This lets the thumbnail
scale about the near corner even when clamping changes the final point.

Keep display selection and native coordinate conversion with each caller.
Stack keeps its primary-display fallback and 14/16 DIP offsets. Quick
Panel's `placeAtCursor` uses different gaps and compares available space
when neither side fits. Preserve that policy and the ring's initial
placement. Do not route these callers through Stack's window loop.
Feedback reserves the 104% footprint once and moves the frame when the
pointer moves. Recompute backing dimensions only when the scale changes.

### Share a passive bitmap window with the hold ring

Start with `quickpanel/hold_surface*.go`. Today `HoldSurface` exposes a
frame, present and close. Its native constructors capture a square size
and an initial origin. The ring painter assumes neutral colors. Passing a
color thumbnail through those constructors unchanged can swap channels,
crop the image or leave the window at its original location.

Extract the common native allocation and teardown into a small
`internal/passivewindow` package consumed by Quick Panel and Helper.
Keep pointer sampling and the existing platform connection with their
current owners. Borrow the X11 connection and root for the visible
session. Never close the reader's connection from a window. Keep the
operation set narrow.

| Operation | Owner and lifetime |
| --- | --- |
| Open | The native thread creates one non-activating, input-transparent surface of the requested pixel extent. Validate limits before allocating. Publish only a complete first frame. |
| Draw and present | The caller paints into a borrowed premultiplied RGBA frame. The backend owns format conversion and native upload. No consumer retains the frame across replacement or close. |
| Move | Change the origin without decoding, allocating or uploading the same pixels again. The ring needs only the initial origin. |
| Close | Release partial or complete native resources exactly once. Invalidate all borrowed pixels. A stale close cannot destroy a successor. |

Keep `HoldSurface.Draw`, hold timing, key sampling and gesture cancellation
with the existing ring. Feed its output into the shared backend. Remove
the displaced native allocation code from the ring. Keep the copy check,
badge, rounded thumbnail and animation timing in the feedback renderer.
Do not add a shared scheduler, overlay registry or generic scene model.

| Platform | Native work that remains |
| --- | --- |
| macOS | Preserve the non-activating panel, ignored mouse events, screen-origin conversion and backing scale. Reacquire AppKit bitmap storage at presentation. |
| Windows | Preserve the transparent layered window and no-activate behavior. Convert to the top-down DIB's premultiplied BGRA order at the backend boundary. |
| X11 | Preserve the empty input shape and request-size checks. The ring uses a circular bounding shape and a 24-bit root visual. A thumbnail needs its own bounds. Verify alpha support before promising a fade. Use a static shaped frame where alpha is unavailable. |
| Wayland | Use only placement and input behavior supported by the compositor. A working interactive Cue surface alone proves neither global tracking nor click-through behavior. |

### Keep interaction and arbitration separate

The passive window has no input callbacks. Fixed corner cards require
hover, close and preview actions. Keep these in `cuenative`, reusing
native text, palette and event handling where compatible. Give the card
its own bounds and hit regions. The current pill assumes 44 DIP height
and uses action IDs. Keep `desktopapp/cue.Surface.Present(PillState, ...)`
and the standalone Cue path specific to actions and transfers.

Wire both presentations in `helper/roles_native.go`. The Helper owns one
optional copy presentation on the resident thread. Reuse the existing
Quick Panel and Stack suppression inputs. At the injected Cue open
function, retire copy feedback before returning the native Cue surface.
Reject a late copy completion while Cue owns the surface or suppression
is active. Serialize this check with presentation on the native thread.
An event-stream check of `Status().Visible` alone can race the first frame.
Do not call `SetSuppressed` on Action Cue to make room for a copy.

Keep copy replacement, expiry and settings changes in one owner. Follow
`helper/hold_ring.go` by coalescing pending work and checking ownership
again after native creation. Do not reuse its key reader or Stack's
33 ms loop. The Settings page sends a sample choice through the existing
Helper connection. It must not maintain a second animation implementation.

### Evidence required for reuse

- Check the installed Helper dependency closure. Exercise the ring and
  Stack before and after extraction, including negative monitor origins,
  mixed scale factors, a pointer between displays and undersized work areas.
- Compare a synthetic asymmetric red/blue image with translucent edges
  across native backends. Check the first frame, maximum scale, corner
  flips, pointer pass-through, foreground focus and native cleanup.
- Interrupt a pending thumbnail with a newer copy, a Cue opening, Stack,
  Quick Panel and feature disablement. Observe which surface actually
  appears. Verify that an old frame or timer cannot revive it.
- Apply the memory gate below to both consumers of the passive window.
  Reject a refactor that makes the existing hold ring retain new resources.

## Copy identity and privacy

The existing `clipboard-copy` hint carries a timestamp and no content,
type or identity. It suffices for Quick Panel prewarming. It cannot
implement per-type filters or identify a thumbnail. Keep this event
unchanged. Never join events by timestamp, read the clipboard again or
query the newest history row. Copy B can replace A before any such read.

Use the same eligibility checks as the existing hint. Allow local feedback
with sync disabled or no targets. Exclude baselines, stale observations,
empty snapshots and applied echoes, including incoming sync writes.
A missed event must never cause a delayed replay on reconnect.

The maintainer approved the configuration and local service additions.
The [private preview contract](../../contracts/local-service-contract.md#desktop-copy-feedback)
uses an opaque correlation ID, a separate owner-only request and one
expiring slot. The existing observation lease ends as usual. The service
keeps no history linkage or durable preview state.

- Deliver type and permitted summary data only to the eligible consumer.
  Keep clipboard bytes, filenames, paths and access tokens out of public
  events, logs, diagnostics and telemetry.
- Skip preparation for disabled types. Prepare a bounded thumbnail only
  for eligible image previews. Respect existing privacy exclusions and
  decoding limits. Never block clipboard observation on UI rendering.
- Bound outstanding work to the latest copy. Release the reference on
  replacement, cancellation, disconnect or expiry, including when Helper
  never reads it. Never extend the original lease indefinitely.
- If the type is unknown, skip feedback. If an eligible image cannot be
  decoded in time, show the check once. Never substitute another image or
  reopen a dismissed preview.

## Ordering and cleanup

Action Cue, active transfers, Quick Panel and Floating Stack take priority.
Drop suppressed feedback. Cancel visible feedback when a higher-priority
interaction takes over. Never queue a replay or dismiss the other interaction.

Each new eligible observation invalidates the previous presentation before
applying type filters. A disabled type can therefore clear a stale preview.
Replay the animation from the start for consecutive enabled copies.
A completion, timer or frame may act only on its own current presentation.
For example, after image A, text B and late completion of A, only B's check
may remain. A's expiry must also leave B alone.

The local replacement rule is F1. Cross-process reference ownership and
cancellation are F2. The [formal verification rules](../../guidelines/formal-verification.md)
apply to three obligations. These decision-local identifiers describe
required evidence, not a completed model check.

- `CF-Current` — Only a response for the current ID and Helper generation may open a surface.
- `CF-Once` — Two concurrent reads cannot both consume one ID.
- `CF-Release` — Expiry, replacement or adapter loss retires the slot even when the event is lost. A cancelled decoder must release its source when it returns.

## Hard memory gate

Allow temporary allocations during presentation. Keep no additional
resident process, thread, goroutine, timer, polling loop, hidden window,
image cache or frame cache. In the disabled path, perform no extra
clipboard reads, preview requests or image work. Decode once per preview.
Move the window without redrawing a stationary image during the hold.
Stop tracking and release native surfaces, buffers, callbacks and service
resources on every exit, including suppression and interrupted animation.

Apply the [Helper idle memory procedure](../../architecture/desktop-benchmark.md#helper-ui-idle-memory-checks)
with these acceptance conditions.

1. Compare a control build without the feature and a candidate on the
   same host with identical profiles, triggers, workloads and service
   state. Establish idle variation from repeated controls before judging
   the candidate. Use identical settling and sampling windows.
2. Measure each affected process separately and the total, including
   `unic-helper`, `unicd` and `unic-desktop` when present. Record the native
   metric per platform. Use physical footprint for the signed macOS Helper.
   Keep the same processes alive across each before/after comparison.
3. Sample disabled, enabled before first display, after first dismissal,
   after 100 consecutive copies, after repeated large images, after
   cancellation or suppression, and after disabling again. Include all
   content types, pointer and corner modes, and Settings previews. Confirm
   that each intended presentation actually appeared.
4. Fail on any reproducible positive idle delta beyond control variation
   in any process or the total, cumulative growth, or retained resources.
   Include retained allocator and native memory in the process measurements.
   A flat Go live heap, process restart or passing the existing 15,000,000-byte
   macOS ARM64 Helper limit cannot waive this gate.
5. Preserve build revisions, platform, workload, raw samples, transient
   peaks, idle deltas, control variation, resource counts and replay steps.
   Report missing or inconclusive measurements as unverified. Require
   native evidence for each supported platform before claiming acceptance.
