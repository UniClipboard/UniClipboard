# iOS Share Extension verification

Run the [mobile conflict suite](../../app/mobile/e2e/conflict/README.md) on a
disposable simulator. Select `--case E2E-02` to exercise direct sending
without Relay. The source is a separate UIKit app. It opens the system
activity controller. Both receivers are real isolated services. Each one
requires approval after a full fingerprint comparison.

## Simulator observations before the content preview was removed

These results describe the earlier build. They do not verify the current
full-height picker, device heading spacing or the one-tap Open Unic action.

On 2026-12-23 the Release simulator build ran on an iPhone 17 Pro with
iOS 26.5. Before initial setup, the extension displayed a preview and kept
Send disabled. After pairing, the driver stopped Unic and shared a new
text item. Selection, deselection and reselection left both histories
unchanged. After Send the selected receiver had one exact match and the
unselected receiver had none. The extension displayed the remote receipt.
Done returned to the source. Process samples found the source running
without the containing app throughout the interaction.

The picker opened at medium height on the portrait iPhone. A swipe up
expanded the picker. Swiping down returned to the system share menu.
For a separate loading check, a second SQLite connection held a write
reservation in the disposable simulator profile. It rolled back without
writing data 3.45 seconds after staging began. The extension displayed
the preview, two placeholders and a disabled Send button during the wait.
The Close and Send button frames stayed identical when the cards appeared.
The delivery runs used no such delay.

The simulator clipboard retained a separate local sample. Resuming Unic
kept that version available for manual capture without a paste prompt.
The selected desktop's latest text stayed unchanged for twelve seconds.
The wider E2E-02 case reports partial coverage because it leaves the
desktop system clipboard untouched.

- A second draft stayed in the extension when the operator dismissed the
  confirmation. Confirming **Save and finish** then returned to the source.
  Opening Unic manually presented the in-app picker once. The picker
  stayed closed on the next launch. Neither desktop received that draft.
- One activity shared eleven items. The receiving desktop exported all
  eleven with matching SHA-256 digests. PNG, JPEG, TIFF, WebP, GIF, HEIC,
  HEIF and HTML kept their original MIME types. The HTTPS link arrived
  as plain text. The ZIP and MP4 remained files with their original names.
  The control's history did not change. The simulator clipboard kept the
  original sample. While the receipt was still visible, the selected
  desktop sent a fresh ZIP back. The extension acknowledged the file
  without launching the containing app.
- For a fresh text item the operator selected both desktops with the second
  offline. The first desktop received it. The other card offered a retry.
  Reconnecting the second desktop did not send the item. After the operator
  tapped Retry, the second desktop received one copy. The first desktop kept
  its original history ID and the extension showed both receipts.
- With private Relay enabled, E2E-01 acknowledged a stored incoming item
  while the extension remained visible. Closing the draft returned to the
  source. The received content appeared in history. The draft did not.
- In dark appearance with accessibility-large text the device cards used
  one column and the primary action remained at the bottom.

A separate layout check rendered the production SwiftUI view with synthetic
German and Russian states at 320 × 302, 375 × 354, 402 × 403 and 540 × 610
points. At the shortest height a long file name originally pushed both
device names out of view. The compact layout kept both names visible. The
primary action stayed 52 points high and retained the same vertical
position at each width across loading, selection, waiting, retry, unconfirmed
receipt and completion. These renders check layout only.

The full run failed the E2E-03 history order assertion. A new clipboard
version was captured after the share. The remote item committed 13.1 seconds
before the new local item. The test expects the opposite order. A fresh
installation running E2E-03 alone reproduced the order with no share exit
marker and a 13.0-second gap. Both items were visible. The check after
the ordering assertion did not run. See the [previous iOS observation](0046-mobile-sync-conflict-priority-and-ordering.md).

## Remaining evidence

Check a signed physical device before treating simulator results as
evidence of memory headroom or transfer reliability under iOS suspension.
Measure first usable frame, peak footprint, transfer time and profile
release independently. Exercise keyboard, app and Shortcuts contention,
trust changes, interrupted transfers, missing receipts, storage limits,
partial retry on a signed device, iPad layout and assistive technologies.
