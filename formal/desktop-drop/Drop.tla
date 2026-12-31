--------------------------- MODULE Drop ---------------------------
EXTENDS Naturals, Sequences
CONSTANT Fault
VARIABLES window, open, chosen, submitted, pending, shown
vars == <<window, open, chosen, submitted, pending, shown>>
Peers == {"a", "b"}
Stages == {"remote", "relay", "written", "discarded"}
Init == /\ window = 1 /\ open = TRUE /\ chosen = "-"
        /\ submitted = <<>> /\ pending = {} /\ shown = {}

\* A native callback fixes one device for this request. A second callback
\* before completion must not resubmit even to the same target.
Accept(p) ==
    /\ open /\ (chosen = "-" \/ (Fault = "duplicate" /\ p = chosen /\ Len(submitted) < 2))
    /\ chosen' = IF chosen = "-" THEN p ELSE chosen
    /\ submitted' = Append(submitted, p)
    /\ UNCHANGED <<window, open, pending, shown>>

\* An observation can outlive its owner. Include other devices' results
\* and local-write outcomes as well as authoritative receipts.
Observe(p, stage) ==
    /\ open /\ chosen # "-" /\ pending = {}
    /\ pending' = {<<window,p,stage>>}
    /\ UNCHANGED <<window, open, chosen, submitted, shown>>

Apply(r) ==
    /\ r \in pending
    /\ pending' = {}
    /\ shown' = IF (Fault = "late" \/ (open /\ r[1] = window))
                   /\ (Fault = "wrong" \/ r[2] = chosen)
                   /\ (Fault = "early" \/ r[3] = "remote")
                THEN {r} ELSE shown
    /\ UNCHANGED <<window, open, chosen, submitted>>

Close ==
    /\ open /\ open' = FALSE /\ shown' = {}
    /\ UNCHANGED <<window, chosen, submitted, pending>>

Reopen ==
    /\ ~open /\ window = 1
    /\ window' = 2 /\ open' = TRUE /\ chosen' = "-" /\ submitted' = <<>>
    /\ UNCHANGED <<pending, shown>>

Next == Close \/ Reopen \/ (\E p \in Peers : Accept(p))
        \/ (\E p \in Peers, stage \in Stages : Observe(p,stage))
        \/ (\E r \in pending : Apply(r))
Spec == Init /\ [][Next]_vars
DropSingleTarget == submitted = <<>> \/ submitted = <<chosen>>
DropRelease == \A r \in shown : open /\ r[1] = window
DropReceipt == \A r \in shown : r[2] = chosen /\ r[3] = "remote"
NeverDelivered == shown = {}
===================================================================
