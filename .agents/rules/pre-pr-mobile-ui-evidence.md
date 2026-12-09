# Pre-PR Mobile UI Visual Evidence (`gh pr comment --attach`)

Unlike Desktop (which can record headless UI previews in GitHub Actions), **Mobile (iOS / Android) cannot record UI in GitHub workflows**. Therefore, whenever a change touches mobile UI or interactive flows (`app/expo/src/**` outside pure non-UI utilities, `app/expo/ios-keyboard/**`, `app/expo/ios-intents/**`, or native UI modules), the **implementing agent MUST capture screenshots or screen recordings locally before opening a PR and attach them to the PR via `gh pr comment --attach`**.

## Required Workflow

1. **Capture visual evidence on a real simulator / emulator** (before creating the PR):
   - **iOS Simulator**:
     - Screenshot: `xcrun simctl io booted screenshot /tmp/unic-ios-<scene>.png`
     - Screen recording: `xcrun simctl io booted recordVideo --codec=h264 /tmp/unic-ios-<flow>.mp4`
   - **Android Emulator**:
     - Screenshot: `adb exec-out screencap -p > /tmp/unic-android-<scene>.png`
     - Screen recording: `adb shell screenrecord /sdcard/unic-android-<flow>.mp4` then `adb pull /sdcard/unic-android-<flow>.mp4 /tmp/`
   - **Maestro E2E**: attach the screenshots / video produced by the Maestro acceptance run.
   - Prefer **video** for animations, navigation transitions, gesture/sheet flows, or bug-fix walkthroughs; use **screenshots** for static layout, typography, or visual polish changes (before/after when helpful).

2. **Attach evidence immediately after `gh pr create`**:
   ```sh
   gh pr comment <pr-number> \
     --body "Mobile UI visual verification (<platform>, <scenario>):" \
     --attach "/tmp/unic-ios-flow.mp4" \
     --attach "/tmp/unic-ios-result.png#Result screen after fix"
   ```
   - Image alt text follows `#` after the file path (`<file>#<alt text>`). Video files render as an inline player and take no `#` alt text.
   - Keep the comment concise and never include clipboard secrets, personal data, or credentials in captured screens.

3. **Honest fallback when no simulator/emulator is available**:
   - Never fabricate or claim UI verification from TypeScript, `npm run verify`, or build checks alone.
   - If the host cannot boot the target simulator/emulator, keep the PR as a **Draft PR**, mark visual verification as `NOT_RUN` with the exact blocker, and do not mark the issue as ready for merge without visual review.

4. **Clean up temporary media & simulators**:
   - After `gh pr comment --attach` succeeds, delete temporary `/tmp/unic-*` media files and shut down any simulator/emulator you booted for the run.
