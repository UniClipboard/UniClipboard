# Asynchronous UI Lifecycle

Desktop and Mobile screens, panels and native sheets must apply asynchronous
results only while the stage or session that requested them is still active.
Check the current identity when the result arrives, including after a screen
loses focus or a panel closes. Discard results from a previous stage or session.

When replacing or reopening a native sheet, wait for the departing sheet to
finish dismissal before presenting the next one. Keep the departing sheet's
content and measured geometry stable through its exit animation. Start the
next entrance only after the panel and native controls are ready. Verify rapid
close and reopen with rendered frames or a native interaction recording.
