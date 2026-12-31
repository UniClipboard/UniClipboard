# Android SMS verification capture

## Reproduce on an Android emulator

Use a fresh Android emulator profile and an isolated paired peer. Install the
Android APK built from the source revision under test. Record the revision,
APK SHA-256, emulator API level and peer revision with the result. Use synthetic
messages only.

1. Finish setup and pair the two profiles. Enable text sync, automatic capture,
   automatic sync, background tasks and background upload. Allow the configured
   background network. Confirm the peer is available.
2. Confirm **Sync SMS verification codes** is off in Android background settings.
   Send a synthetic SMS and check that neither profile gains a history entry.
3. Enable the setting and grant incoming SMS access. Press Home and keep the
   background runtime active. Do not force-stop the app.
4. Send an unambiguous SMS with a new synthetic code. For example:

   ```sh
   adb -s emulator-5554 emu sms send 15555550100 'Your verification code is 538274'
   ```

   Confirm the sender and peer histories contain the code once. Confirm the
   Android clipboard retains its previous value. Confirm the SMS body and
   sender do not appear as history content.
5. Repeat with a message containing two distinct candidate codes. Confirm
   neither candidate reaches either history.
6. Repeat with fresh codes after revoking incoming SMS permission, after
   switching off background upload, and after switching off automatic sync.
   Confirm there is no new entry on the peer. Check the app settings after
   revoking permission.
7. Save the synthetic inputs, timestamps and local and peer results with the
   APK SHA-256. Retain the first failure before any retry.

If the Engine cannot dispatch when the code is captured, the ordinary local
history and sync rules apply. This capture does not create a pending resend for
a peer that connects later.

## Acceptance status

Android API 34 emulator acceptance used an isolated ARM64 Release APK and a
paired macOS headless Engine. The Android activity was in the background and
the foreground sync service remained active. A synthetic SMS produced one
local history entry and one remote history entry with the exact six-digit code.
The peer history did not change for the default-off, ambiguous, background
upload disabled, automatic sync disabled, or permission revoked cases.
After the automatic sync case, the local history still contained the captured
code. After permission revocation, the setting appeared off.

The emulator APK SHA-256 was
`8bdaf9156f367ca38d02d210a307af1184cb85eebfaf6eb717afa46b3c27ae59`.
The local receipt and screenshots are in
`app/mobile/e2e/results/android-sms-capture/`. Physical-device delivery and
system clipboard readback were not run.
