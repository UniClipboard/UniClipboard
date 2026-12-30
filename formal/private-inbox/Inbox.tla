---------------------------- MODULE Inbox ----------------------------
EXTENDS Naturals
CONSTANT Fault
VARIABLES phase, rows, held, exists, failed, crash, saved, opened
vars == <<phase, rows, held, exists, failed, crash, saved, opened>>

Init == /\ phase = "publishing" /\ exists = TRUE /\ rows = 0 /\ held = 0
        /\ failed = FALSE /\ crash = FALSE /\ saved = FALSE /\ opened = FALSE

Adopt == /\ phase = "publishing"
         /\ phase' = "adopted" /\ held' = 1
         /\ UNCHANGED <<rows, exists, failed, crash, saved, opened>>
Commit == /\ phase = "adopted" /\ rows' \in 0..2
          /\ phase' = "ready"
          /\ UNCHANGED <<exists, held, failed, crash, saved, opened>>
Open == /\ rows > 0 /\ held < 2 /\ held' = held + 1
        /\ UNCHANGED <<phase, rows, exists, failed, crash, saved, opened>>
Release == /\ phase = "ready" /\ held > 0 /\ held' = held - 1
           /\ UNCHANGED <<phase, rows, exists, failed, crash, saved, opened>>
Delete == /\ rows > 0 /\ rows' = rows - 1
          /\ UNCHANGED <<phase, held, exists, failed, crash, saved, opened>>
OpenInput == /\ held > 0 /\ ~opened /\ ~saved /\ opened' = TRUE
         /\ UNCHANGED <<phase, rows, held, exists, failed, crash, saved>>
Save == /\ opened /\ opened' = FALSE /\ saved' = TRUE
        /\ UNCHANGED <<phase, rows, held, exists, failed, crash>>
Restart == /\ ~crash /\ crash' = TRUE /\ held' = 0 /\ phase' = "ready"
           /\ opened' = FALSE /\ UNCHANGED <<exists, rows, failed, saved>>
Eligible == /\ (phase = "ready" \/ Fault = "early")
            /\ (rows = 0 \/ (Fault = "shared" /\ rows = 1))
            /\ (held = 0 \/ Fault = "busy") /\ exists
Fail == /\ Eligible /\ ~failed /\ failed' = TRUE
        /\ UNCHANGED <<phase, rows, held, exists, crash, saved, opened>>
Reap == /\ Eligible /\ (~failed \/ Fault # "stuck") /\ exists' = FALSE
        /\ UNCHANGED <<phase, rows, held, failed, crash, saved, opened>>
Next == Adopt \/ Commit \/ Open \/ Release \/ Delete \/ OpenInput \/ Save
        \/ Restart \/ Fail \/ Reap
Spec == Init /\ [][Next]_vars /\ WF_vars(Reap)
KeepPublication == phase # "publishing" \/ exists
KeepRows == rows = 0 \/ exists
KeepHolder == held = 0 \/ exists
Reclaimed == (phase = "ready" /\ rows = 0 /\ held = 0) ~> ~exists
InputAfterCleanup == ~(opened /\ ~exists)
SavedAfterCleanup == ~(saved /\ ~exists)
======================================================================
