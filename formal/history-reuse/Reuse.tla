---------------------------- MODULE Reuse ----------------------------
EXTENDS Naturals
CONSTANT Fault
VARIABLES kind, live, pending, verified, result
vars == <<kind, live, pending, verified, result>>

\* One original and a second submission. Only a rich receipt can authorize
\* an automatic plain projection. Files may be staged in either order.
Init == /\ kind \in {"richEcho","explicit","exactLocal","exactRemote","different"}
        /\ live = "absent" /\ pending = "new"
        /\ verified = FALSE /\ result = "waiting"
File == kind \in {"exactLocal","exactRemote"}
Eligible == File \/ kind = "richEcho"

First == /\ live = "absent" /\ live' = "original"
         /\ UNCHANGED <<kind, pending, verified, result>>
Stage == /\ pending = "new" /\ (File \/ live # "absent")
         /\ pending' = "ready"
         /\ UNCHANGED <<kind, live, verified, result>>
Verify == /\ pending = "ready" /\ live = "original" /\ ~verified
          /\ verified' = TRUE
          /\ UNCHANGED <<kind, live, pending, result>>
Invalidate == /\ live = "original" /\ result = "waiting"
              /\ live' \in {"deleted","modified"}
              /\ UNCHANGED <<kind, pending, verified, result>>
Publish == /\ pending = "ready" /\ live # "absent"
           /\ live = "original" => verified
           /\ pending' = "done"
           /\ result' = IF (Eligible \/ Fault = "broad") /\
                           (live = "original" \/ (Fault = "stale" /\ verified)) /\
                           ~(Fault = "miss" /\ File)
                        THEN "reuse" ELSE "insert"
           /\ UNCHANGED <<kind, live, verified>>
Next == First \/ Stage \/ Verify \/ Invalidate \/ Publish
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)
LiveOnly == result = "reuse" => live = "original"
ExactScope == result = "reuse" => Eligible
OneRow == (Eligible /\ live = "original") => result # "insert"
Completes == <>(result # "waiting")
NoEcho == ~(kind = "richEcho" /\ result = "reuse")
=====================================================================
