-------------------------- MODULE Handoff ---------------------------
EXTENDS Naturals
CONSTANT Fault
VARIABLES receipt, manual, captured, prior, result
vars == <<receipt, manual, captured, prior, result>>
Init == /\ receipt = "none" /\ captured = FALSE /\ prior = "none"
        /\ manual \in BOOLEAN /\ result = "pending"
Receive == /\ receipt = "none"
           /\ receipt' \in {"exact","size","expired","untrusted","used"}
           /\ UNCHANGED <<manual, captured, prior, result>>
Capture == /\ ~captured /\ captured' = TRUE /\ prior' = receipt
           /\ UNCHANGED <<manual, receipt, result>>
Prune == /\ captured /\ receipt = "exact" /\ result = "pending"
         /\ receipt' = "pruned" /\ UNCHANGED <<manual, captured, prior, result>>
Intervene == /\ ~captured /\ receipt = "exact"
             /\ receipt' = "intervened" /\ UNCHANGED <<manual, captured, prior, result>>
Duplicate == /\ (~manual \/ Fault = "manual")
             /\ ~(Fault = "prune" /\ receipt = "pruned")
             /\ (prior = "exact" \/ (Fault = "reuse" /\ prior = "intervened")
                 \/ (Fault = "size" /\ prior = "size")
                 \/ (Fault = "late" /\ receipt = "exact"))
Dispatch == /\ captured /\ result = "pending"
            /\ result' = IF Fault = "block" \/ (Duplicate /\ Fault # "send")
                         THEN "local" ELSE "queued"
            /\ UNCHANGED <<receipt, manual, captured, prior>>
Next == Receive \/ Capture \/ Prune \/ Intervene \/ Dispatch
Spec == Init /\ [][Next]_vars /\ WF_vars(Capture) /\ WF_vars(Dispatch)
Bridge == result = "local" => (~manual /\ prior = "exact")
NoRepeat == result = "queued" => (manual \/ prior # "exact")
Done == <>(result # "pending")
=====================================================================
