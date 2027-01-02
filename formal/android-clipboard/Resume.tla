--------------------------- MODULE Resume ---------------------------
EXTENDS Naturals
CONSTANT Fault
VARIABLES phase, host, engine, queued, sent, write
vars == <<phase, host, engine, queued, sent, write>>

Init == /\ phase = "running" /\ host = 2 /\ engine = 2
        /\ queued = TRUE /\ sent = {} /\ write = "pending"
Suspend == /\ phase = "running" /\ phase' = "paused"
           /\ engine' = 0 /\ host' = IF Fault = "retain" THEN host ELSE 0
           /\ UNCHANGED <<queued, sent, write>>
ResumeMonitor == /\ phase = "paused" /\ phase' \in {"seed", "fresh"}
                 /\ UNCHANGED <<host, engine, queued, sent, write>>
Late == /\ queued /\ queued' = FALSE
        /\ sent' = IF phase # "running" /\ Fault = "late" THEN sent \cup {"old"} ELSE sent
        /\ UNCHANGED <<phase, host, engine, write>>
Seed == /\ phase = "seed" /\ phase' = "fresh"
        /\ host' = 1 /\ engine' = 1
        /\ sent' = IF Fault = "upload" THEN sent \cup {"paused"} ELSE sent
        /\ UNCHANGED <<queued, write>>
Fresh == /\ phase = "fresh" /\ phase' = "done"
         /\ host' = IF host = 0 THEN 2 ELSE host + 1
         /\ engine' = IF host = engine THEN host' ELSE engine
         /\ sent' = IF host = engine THEN sent \cup {"fresh"} ELSE sent
         /\ UNCHANGED <<queued, write>>
LostResult == /\ phase = "fresh" /\ phase' = "recover"
              /\ engine' = 2 /\ host' = 1
              /\ UNCHANGED <<queued, sent, write>>
Recover == /\ phase = "recover" /\ phase' = "fresh"
           /\ host' = 1 /\ engine' = IF Fault = "skip" THEN engine ELSE 1
           /\ UNCHANGED <<queued, sent, write>>
Apply == /\ phase \in {"seed", "fresh", "done"} /\ write = "pending"
         /\ write' = IF host = engine THEN "ticket" ELSE "conflict"
         /\ UNCHANGED <<phase, host, engine, queued, sent>>
Next == Suspend \/ ResumeMonitor \/ Seed \/ Late \/ Fresh \/ LostResult \/ Recover \/ Apply
Spec == Init /\ [][Next]_vars /\ WF_vars(Suspend) /\ WF_vars(ResumeMonitor)
        /\ WF_vars(Seed) /\ WF_vars(Recover) /\ SF_vars(Fresh) /\ WF_vars(Apply)
CurrentRead == "old" \notin sent
BaselineOnly == "paused" \notin sent
Aligned == write # "conflict"
Progress == <>("fresh" \in sent /\ write = "ticket")
NoRecovery == phase # "recover"
=====================================================================
