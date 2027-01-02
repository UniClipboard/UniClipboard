# Android clipboard resume

F2. One Android worker and one Engine cross one suspension of configured background sending with a pending
read. Positions encode no observer (0), a baseline (1) and a change (2).
`CurrentRead` excludes callbacks from a retired monitor. `BaselineOnly`
excludes paused copies from dispatch. `Aligned` covers the position check
on an otherwise eligible write, including a receipt arriving before a read.
`Progress` assumes the worker runs, a fresh read eventually succeeds despite
lost results and an eligible write is requested. Recovery is serialized
with ticket requests. OS permission, actual writes and transport are outside
the model.

Run `go run ./tools/formalcheck all android-clipboard`. Compare the retained
position and missed recovery traces with `ClipboardResumeTest.wifiResume`
and `ClipboardObservationTest` in the Android suite. The lost result probe
represents an accepted change whose return value never reached the worker.
