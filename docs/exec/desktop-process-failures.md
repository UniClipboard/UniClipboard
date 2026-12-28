# Desktop process separation failure inventory

Specified before the process-role implementation. The acceptance entry is
`make desktop-e2e CASE=desktop-processes`.

## Failures to prevent

1. A saved lightweight or background preference suppresses a manual request to open GUI.
2. A running unicd prevents a tray command from creating a visible GUI process.
3. Closing the GUI hides a resident renderer instead of terminating its process.
4. Reopening the GUI creates duplicate processes or replaces durable history.
5. The quick panel shares the GUI process or requires an open GUI.
6. Concurrent launch creates duplicate tray, GUI, shortcut or adapter owners.
7. A foreign profile or executable can activate or terminate another profile.
8. A stale PID or endpoint blocks recovery after a role crash.
9. A GUI or panel crash terminates the tray or the service without an explicit close/handoff.
10. A service restart leaves a stale adapter or applies disconnected backlog.
11. Explicit Quit leaves owned roles, adapter registrations or an owned service.
12. Explicit Quit terminates an independently started service.
13. Setup or migration starts capture before its completion barrier.
14. Shortcut or native permission failure is presented as success.
15. Two adapters write or observe the same content and create synchronization echo.
16. A process fixture is reported as native tray, focus or paste acceptance.
17. Tray startup replaces an independently started standalone service.
18. Tray startup adopts a live desktop-owned or CLI-temporary service.
19. Invalid daemon paths or an unknown listener are modified before identity validation.
20. An owned service survives ordinary owner failure without an acknowledged handoff, or shutdown stops an adopted standalone service.
21. Lightweight GUI close leaves tray, panel, shortcut or adapter resources resident.
22. Lightweight close restarts Engine instead of retaining the exact service generation.
23. A stale GUI-close notification shuts down a newly opened GUI.
24. Login/background startup creates a GUI after completed lightweight setup.
25. Background startup bypasses pending setup or offline migration.
26. The first native quick-panel request reports visible state while the OS window stays hidden. Windows native run `native-18` reproduced this before the explicit initial Show/Focus correction.
27. Desktop mode changes are saved but the close operation uses stale watcher state.
28. A malformed external TOML edit strands a lightweight tray instead of closing under the last valid saved mode.
29. A cold background/manual launch loses activation while ownership is transient. Four real-process attempts did not reproduce this hypothesis; this is not proof that all scheduler interleavings were exercised.

The update role may install before confirmation, keep a deferred installer
blocked, or relaunch twice on repeated confirmation. A display-only preference
change may leave the service value unchanged. Exercise the production session
with the private daemon. Substitute the archive and native installer. Observe
installation and relaunch counts after the session stops. Keep the original
Helper and service running throughout the check.

The Quick Panel fixture can reject a valid file restore if it hides the file
list generation assigned by the directory clipboard. A replacement during
target activation must still block paste. Check both outcomes through the
real adapter and keep the system clipboard outside this case.

## Evidence boundary

The process case must execute actual OS processes and the production local service,
profile storage, role transport and lifecycle code. A build-tagged nonvisual host
may replace native rendering and clipboard access. Such a host does not prove
native tray visibility, OS shortcut delivery, focus restoration or paste insertion.

The receipt records role PIDs, launcher and role-acquisition timestamps, binary hashes, source identity,
command results, durable history and settings checks, and cleanup results.
Role acquisition time is not a kernel process creation timestamp.
The canonical runner retains the receipt and SHA256SUMS. Replay uses the entry above. It removes
private binaries, profiles and logs after cleanup.
