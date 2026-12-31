------------------------------ MODULE Reports ------------------------------
EXTENDS Naturals
CONSTANT Fault

\* One validated body and key. A retry may overtake the first request.
\* The pair represents the ID and expiry chosen at the first commit.
VARIABLES client, attempts, pending, reply, loss, commits, receipt, stored,
          deleted, marker, clock, swept, page, granted, violation
upload == <<attempts, pending, reply, loss>>
db == <<commits, receipt, stored, deleted, marker, clock, swept>>
reader == <<page, granted>>
vars == <<client, upload, db, reader, violation>>

Init ==
    /\ client = "preview" /\ attempts = 0 /\ pending = 0
    /\ reply = FALSE /\ loss = "none" /\ commits = 0 /\ receipt = <<0,0>>
    /\ stored = FALSE /\ deleted = FALSE /\ marker = FALSE
    /\ clock = "open" /\ swept = FALSE /\ page = "idle"
    /\ granted = TRUE /\ violation = "none"

Confirm ==
    /\ client = "preview" /\ client' = "ready"
    /\ UNCHANGED <<upload, db, reader, violation>>

Send ==
    /\ client \in {"ready", "retry"} \/ (client = "preview" /\ Fault = "silent")
    /\ clock = "open" /\ attempts < 2
    /\ attempts' = attempts + 1 /\ pending' = pending + 1
    /\ client' = "waiting" /\ reply' = (reply \/ Fault = "early")
    /\ violation' = IF client = "preview" THEN "silent" ELSE violation
    /\ UNCHANGED <<loss, db, reader>>

\* With the window closed a removed marker cannot allow a delayed create.
\* deleted is history for the safety check, not the admission guard.
Commit ==
    /\ pending > 0 /\ (clock = "open" \/ (deleted /\ Fault = "late"))
    /\ ~marker \/ Fault = "revive"
    /\ pending' = pending - 1 /\ stored' = TRUE /\ reply' = (Fault # "silentCommit")
    /\ commits' = IF commits = 0 \/ Fault = "duplicate" THEN commits + 1 ELSE commits
    /\ receipt' = CASE commits = 0 -> <<1,1>>
                    [] Fault = "renew" -> <<1,2>>
                    [] Fault = "replace" -> <<2,1>>
                    [] OTHER -> receipt
    /\ violation' = IF deleted \/ clock # "open" THEN "recreate" ELSE violation
    /\ UNCHANGED <<client, attempts, loss, deleted, marker, clock, swept, reader>>

Lose ==
    /\ client = "waiting" /\ loss = "none"
    /\ client' = "unknown" /\ reply' = FALSE
    /\ loss' = IF reply THEN "after" ELSE "before"
    /\ UNCHANGED <<attempts, pending, db, reader, violation>>

Timeout ==
    /\ client = "waiting" /\ clock # "open" /\ Fault # "hang"
    /\ client' = "unknown" /\ reply' = FALSE
    /\ UNCHANGED <<attempts, pending, loss, db, reader, violation>>

Live == stored /\ ~deleted /\ clock # "expired"
Check ==
    /\ client = "unknown" /\ clock # "expired"
    /\ client' = IF Live THEN "hit" ELSE "miss"
    /\ UNCHANGED <<upload, db, reader, violation>>

\* A missing receipt is only a snapshot. Commit can follow Check.
CheckLost ==
    /\ client \in {"hit","miss"} /\ client' = "unknown"
    /\ UNCHANGED <<upload, db, reader, violation>>

Receive404 ==
    /\ client = "miss" /\ attempts = 1 /\ clock = "open"
    /\ client' = "retry"
    /\ UNCHANGED <<upload, db, reader, violation>>

Deleting == client \in {"deleting", "ack", "removed"}
Show ==
    /\ clock # "expired"
    /\ client = "hit" \/ (reply /\ (client = "waiting" \/ (Deleting /\ Fault = "stale")))
    /\ client' = "shown" /\ reply' = FALSE
    /\ violation' = IF Deleting THEN "restore" ELSE violation
    /\ UNCHANGED <<attempts, pending, loss, db, reader>>

\* A restart reads the persisted intent even when the server's 204 was lost.
Intent ==
    /\ attempts > 0 /\ ~Deleting /\ client' = "deleting"
    /\ UNCHANGED <<upload, db, reader, violation>>

Delete ==
    /\ client = "deleting" /\ client' = "ack"
    /\ deleted' = TRUE /\ marker' = (clock = "open")
    /\ UNCHANGED <<upload, commits, receipt, stored, clock, swept, reader, violation>>

Crash ==
    /\ client = "ack" /\ client' = IF Fault = "volatile" THEN "unknown" ELSE "deleting"
    /\ UNCHANGED <<upload, db, reader, violation>>

Accept204 ==
    /\ client = "ack" /\ client' = "removed"
    /\ UNCHANGED <<upload, db, reader, violation>>

Tick ==
    /\ clock # "expired"
    /\ clock' = IF clock = "open" THEN "closed" ELSE "expired"
    /\ marker' = FALSE
    /\ UNCHANGED <<client, upload, commits, receipt, stored, deleted, swept, reader, violation>>

\* One guaranteed cleanup pass by the deadline. Actual elapsed time is external.
Sweep ==
    /\ (clock = "expired" \/ deleted) /\ ~swept
    /\ stored' = (stored /\ Fault = "leak") /\ swept' = TRUE
    /\ UNCHANGED <<client, upload, commits, receipt, deleted, marker, clock, reader, violation>>

\* Each page needs an exact ID and a live support key. The key may
\* expire or be revoked after preparation and before the final decision.
Prepare ==
    /\ page = "idle" /\ Live /\ granted
    /\ page' \in {"prepared", "prefix"}
    /\ UNCHANGED <<client, upload, db, granted, violation>>

Revoke ==
    /\ granted /\ granted' = FALSE
    /\ UNCHANGED <<client, upload, db, page, violation>>

Release ==
    /\ page = "prepared" \/ (page = "prefix" /\ Fault = "prefixRead")
    /\ (Live \/ Fault = "cached") /\ (granted \/ Fault = "oldGrant")
    /\ page' = "released"
    /\ violation' = IF Live /\ granted /\ page = "prepared" THEN violation ELSE "read"
    /\ UNCHANGED <<client, upload, db, granted>>

Next == Confirm \/ Send \/ Commit \/ Lose \/ Timeout \/ Check \/ CheckLost
        \/ Receive404 \/ Show \/ Intent \/ Delete \/ Crash \/ Accept204
        \/ Tick \/ Sweep \/ Prepare \/ Revoke \/ Release
Spec == Init /\ [][Next]_vars /\ WF_vars(Commit) /\ WF_vars(Show)
        /\ WF_vars(Timeout) /\ WF_vars(Sweep)

Confirmed == violation # "silent"
OneReceipt == /\ commits <= 1 /\ (client = "shown" => commits = 1)
              /\ (commits = 1 => receipt = <<1,1>>)
Removed == violation \notin {"recreate","restore"} /\ (deleted => Deleting)
Authorized == violation # "read"
Completes == (client = "waiting") ~> (client # "waiting")
Cleaned == (deleted \/ clock = "expired") ~> ~stored
NoRecovery == ~(loss = "after" /\ attempts = 1 /\ client = "shown" /\ page = "released")
=============================================================================
