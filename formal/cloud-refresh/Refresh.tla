--------------------------- MODULE Refresh ---------------------------
EXTENDS Naturals
CONSTANT Fault

\* One sign-in, two rotations. A new owner may have cached generation 0.
\* The client lock covers load through save, not the lifetime of a packet.
VARIABLES disk, pending, current, bound, ended,
          phase, old, key, cancelled, lost, late, badGrant
vars == <<disk, pending, current, bound, ended, phase, old, key,
          cancelled, lost, late, badGrant>>

Init ==
    /\ disk = 0 /\ pending = 0 /\ current = 0 /\ bound = 0 /\ ended = FALSE
    /\ phase = "idle" /\ old = 0 /\ key = 0
    /\ cancelled = "none" /\ lost = "none" /\ late = <<0,0>> /\ badGrant = FALSE

Load ==
    /\ phase = "idle" /\ disk < 2 /\ ~ended
    /\ old' = IF Fault = "cached" THEN 0 ELSE disk
    /\ phase' = "loaded"
    /\ cancelled' = IF cancelled = "before" THEN "released" ELSE cancelled
    /\ UNCHANGED <<disk, pending, current, bound, ended, key, lost, late, badGrant>>

\* 0 denotes absence. Distinct generated ids stand for unpredictable values.
Prepare ==
    /\ phase = "loaded"
    /\ key' = IF pending = 0 THEN old + 1
              ELSE IF Fault = "replace" THEN 3 ELSE pending
    /\ pending' = IF Fault = "volatile" THEN 0 ELSE key'
    /\ phase' = "prepared"
    /\ UNCHANGED <<disk, current, bound, ended, old, cancelled, lost, late, badGrant>>

Step(from, to) ==
    /\ phase = from /\ phase' = to
    /\ UNCHANGED <<disk, pending, current, bound, ended, old, key,
                   cancelled, lost, late, badGrant>>

\* The server transaction either creates a successor or recovers exactly
\* the one still live for this predecessor and operation. No second rotation.
Recover(g, id) ==
    /\ Fault # "rejectRetry"
    /\ IF Fault = "stale" THEN g < current /\ id = g + 1
       ELSE g + 1 = current /\ ((id # 0 /\ id = bound) \/ Fault = "unbound")
    /\ (~ended \/ Fault = "revived")

Cloud ==
    /\ phase = "sent"
    /\ LET fresh == old = current /\ ~ended
           accept == fresh \/ Recover(old, key)
       IN /\ current' = IF fresh THEN current + 1 ELSE current
          /\ bound' = IF fresh THEN key ELSE bound
          /\ phase' = IF accept THEN "reply" ELSE "rejected"
          /\ badGrant' = (badGrant \/ (accept /\ ended))
    /\ UNCHANGED <<disk, pending, ended, old, key, cancelled, lost, late>>

Store ==
    /\ phase = "received"
    /\ disk' = old + 1 /\ pending' = 0 /\ phase' = "idle"
    /\ UNCHANGED <<current, bound, ended, old, key, cancelled, lost, late, badGrant>>

Cancel ==
    /\ cancelled = "none" /\ phase \in {"loaded", "prepared", "sent", "reply"}
    /\ cancelled' = IF phase \in {"loaded", "prepared"} THEN "before" ELSE "after"
    /\ phase' = IF cancelled' = "before"
                THEN IF Fault = "ignorePre" /\ phase = "prepared" THEN "sent" ELSE "idle"
                ELSE IF Fault = "detachLate" THEN "idle" ELSE phase
    /\ UNCHANGED <<disk, pending, current, bound, ended, old, key, lost, late, badGrant>>

\* A crash before intent, before dispatch, with an uncertain outcome or
\* before the final atomic rename loses only volatile state. A sent packet
\* can still commit on Cloud before or after the retried request.
Lose ==
    /\ lost = "none" /\ phase \in {"loaded", "prepared", "sent", "reply", "received"}
    /\ lost' = phase /\ phase' = "idle"
    /\ late' = IF phase = "sent" THEN <<old,key>> ELSE <<0,0>>
    /\ UNCHANGED <<disk, pending, current, bound, ended, old, key, cancelled, badGrant>>

DelayedFirstCommit ==
    /\ late[1] = current /\ ~ended /\ late[2] # 0
    /\ current' = current + 1 /\ bound' = late[2] /\ late' = <<0,0>>
    /\ UNCHANGED <<disk, pending, ended, phase, old, key, cancelled, lost, badGrant>>

\* The family expires or is revoked. An earlier successful reply may
\* still reach disk but cannot make the family live again.
End ==
    /\ ~ended /\ ended' = TRUE
    /\ UNCHANGED <<disk, pending, current, bound, phase, old, key,
                   cancelled, lost, late, badGrant>>

\* Challenge the recovery path with an old request, missing or mismatched
\* id, or a request made after revocation. Deliberate misuse ends progress.
Challenge(g, id) ==
    /\ g < current
    /\ (ended \/ g + 1 # current \/ id = 0 \/ id # bound)
    /\ badGrant' = (badGrant \/ Recover(g, id))
    /\ ended' = TRUE
    /\ UNCHANGED <<disk, pending, current, bound, phase, old, key, cancelled, lost, late>>

Advance == Load \/ Prepare \/ Step("prepared", "sent") \/ Cloud
           \/ Step("reply", "received") \/ Store
Next == Advance \/ Cancel \/ Lose \/ DelayedFirstCommit \/ End
        \/ \E g \in 0..1, id \in 0..3 : Challenge(g, id)
Spec == Init /\ [][Next]_vars /\ WF_vars(Advance)

Protected ==
    /\ cancelled = "before" => phase = "idle"
    /\ (cancelled = "after" /\ lost = "none" /\ phase = "idle") => disk = current
Reloaded == phase = "loaded" => old = disk
OnlyLive == ~badGrant
Durable == phase = "sent" => pending # 0
RetryIdentity == (current > disk /\ ~ended) => pending = bound
Converges == <> (disk = 2 \/ ended)
NoRecovery == ~(lost = "reply" /\ disk = 2 /\ ~ended)
=======================================================================
