# 0063 · Android clipboard recovery after an empty or unreadable clipboard

- Status: Proposed for discussion
- Date: 2026-12-12

## Observation and reproduction

On a Galaxy S24 Ultra running Android 17, Windows received five
`remote_received` acknowledgements from Unic Android 3.6.0 build 240 after
a phone reboot. Shizuku was running and the phone was unlocked. Android's
system clipboard remained empty. A further transfer reproduced the failure.
Copying locally, opening Unic, returning to the previous app and copying
again on Windows restored paste. This sequence does not isolate which step
was necessary.

Use a paired Android 17 test phone and synthetic text only. A local copy
can reach all enabled peers. In a disposable checkout, edit
[ClipboardFixture.java](../../../app/expo/e2e/fixtures/android-clipboard/ClipboardFixture.java)
next to `build.sh`. The script compiles that file. The stock fixture
cannot clear the clipboard. Add this handler after `setContentView(status);`
in `onCreate` to check the displayed test marker before clearing.

```java
status.setOnClickListener(v -> {
    ClipboardManager cm = getSystemService(ClipboardManager.class);
    ClipData clip = cm.getPrimaryClip();
    if (clip == null || clip.getItemCount() != 1) return;
    String text = String.valueOf(clip.getItemAt(0).getText());
    if (!text.startsWith("QC3106_before_") ||
            !("Clipboard: " + text).contentEquals(status.getText())) return;
    cm.clearPrimaryClip();
    finish();
});
```

For a fresh install, run these commands from that checkout's root with
one test phone connected. Each new output directory gets a new signing
key. If the fixture is already installed, set `out` to its original
directory containing `fixture.keystore` instead of running `mktemp`, and
use `adb install -r "$out/ClipboardFixture.apk"` after rebuilding.
If that key is unavailable, use a clean test device or remove only the
disposable fixture with `adb uninstall app.uniclipboard.e2e.clipboard`
before a fresh install. Uninstalling deletes the fixture's data.

```sh
out=$(mktemp -d) &&
bash app/expo/e2e/fixtures/android-clipboard/build.sh "$out" &&
  adb install "$out/ClipboardFixture.apk"
```

Stop unless installation prints `Success`. Use a fresh suffix in place of
`01` each run. For targeted sends on Windows, replace `PHONE_ID` with the
paired phone's ID from `unic device list`.

1. Enable Auto-copy received, Auto-send copied, background receive and
   upload. Select Shizuku for background reading. For a separate run,
   select ADB events. Keep Unic in the background and the phone unlocked
   for the transfers.
2. Set a nonempty local baseline on Android with
   `adb shell am start -n app.uniclipboard.e2e.clipboard/.ClipboardFixture --es clipboardText QC3106_seed_01`.
   Wait until Unic history on Windows shows that exact text from the
   phone. If it does not arrive, stop and check the phone-to-Windows path.
3. Run `unic send --to PHONE_ID --text QC3106_before_01 --json` on Windows.
   Check for `remote_received` and reopen the fixture without extras using
   `adb shell am start -n app.uniclipboard.e2e.clipboard/.ClipboardFixture`.
   Stop unless both the receipt and the new marker appear. A failed
   control cannot establish the effect of clearing the clipboard.
4. Tap the displayed marker once. Check that the fixture closes.
   Reopen it without extras and check for `Clipboard: (empty)`. Stop if
   either check fails. An empty display alone cannot rule out a denied read.
5. Run `unic send --to PHONE_ID --text QC3106_after_01 --json` on Windows.
   Check the receipt, reopen the fixture without extras and try pasting
   into an unrelated Android text field before opening Unic to check
   history. Record each outcome separately. Test reboot and delivery
   during lock in separate runs.

On the same phone with official Android 3.7.0 build 248 and Windows 2.5.1
build 2, one Shizuku run and one ADB events run passed the control.
After the clear, both runs returned `remote_received` and showed the new
marker in Unic history, but the fixture stayed empty and paste inserted
nothing. Two earlier ADB events runs failed the control and were excluded.
The passing ADB events control followed a restart of Unic while unlocked.
Build 248 predates [the unlock fix](https://github.com/UniClipboard/UniClipboard/pull/3278).
These runs do not establish the behavior of a build containing that fix.

## Failure path

In builds 243 and 244, `ClipboardUserService.getPrimaryClipVersion` returns null
when Android returns no clip. An empty clipboard, a locked device and a
denied read can all look this way. The automatic guard in
`UnicEngineHost.applyReceivedToClipboard` requires a known matching
version. It can report a deferred result. The foreground and background
selectors only consider available receipts, so unlocking alone does not
retry that item. The exact deferral reason on the affected phone was
not recorded.

The [Android host](../../architecture/overview.md#expo-mobile-client-and-in-process-engine)
owns this decision. Keep the [Engine apply contract](../../contracts/engine-contract.md#82-应用流程)
and reconnect eligibility unchanged. Acknowledging delivery cannot prove
that Android wrote the clipboard. [PR #3096](https://github.com/UniClipboard/UniClipboard/pull/3096)
addresses capture across app switches in the other direction.

## Options and recommendation

1. **Keep ambiguous reads manual.** This protects newer local content but
   can require manual action after Android clears the clipboard.
2. **Test a verified empty observation for fresh text first.** Require
   an unlocked interactive device, current authorization and independent
   evidence that reading is possible. A false `hasPrimaryClip()` alone
   cannot establish access. Record an empty observation before delivery.
   Require reliable evidence that the observation stayed unchanged up to
   the write. If observation was interrupted or a copy or clear occurred,
   keep the receipt manual, even if the clipboard is empty again.
   Never use a non-empty clip first seen at write time to authorize its
   own replacement. Recheck the version immediately before writing and
   verify ownership on read-back. A competing copy between the check
   and the write remains possible.
3. **Evaluate an unlock retry separately.** Keep at most one eligible
   text receipt in memory, only for a known temporary lock. Require a
   pre-lock checkpoint, unchanged observation epoch, sequence and content,
   current policy and a fresh automatic apply ticket. Drop the retry on
   a local copy or clear, expiry, supersession, sharing, restart, loss of
   access or an observation gap. Empty snapshots on both sides of a gap
   cannot exclude a copy followed by a clear. Never replay the deferred
   queue.

Try option 2 on one supported route. If that route cannot distinguish
empty from denied, retain option 1. A listener experiment could reduce
idle polling but adds Binder lifecycle, fallback and OEM compatibility
risks. It can be evaluated independently.

## Evidence before enabling recovery

A separate prototype using build 240's Engine and a modified Android host
applied synthetic text to an empty clipboard and applied a locked receipt
after unlock on one phone. It bundled several changes. It did not establish
safe conflict handling or support across devices.

- Verify actual paste after an explicit clear, natural expiry and same-text
  recopy. Check that no item echoes back to the sender.
- Test denied reads, revoked permission, Shizuku death, cold start without
  a checkpoint and expired or superseded receipts. Expect no overwrite.
- Race a local copy and a clear against delivery and unlock. Include two
  senders, sharing and policy changes. An ambiguous read-back must never
  advance the applied baseline.
- Start empty, copy locally, then clear before delivery. Even if both
  snapshots are empty, the clear must win. Repeat with an observation gap
  and verify that neither case causes an automatic write.
- Repeat on stock Android and an OEM build. Use synthetic markers and
  record only outcomes, without clipboard contents or device identifiers.

Which supported Android access routes, if any, can prove that an empty
clipboard is readable? That is the decision needed before implementation.
