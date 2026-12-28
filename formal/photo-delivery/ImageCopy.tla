---------------------------- MODULE ImageCopy ----------------------------
CONSTANT Fault
VARIABLES phase, valid, changed, overwritten, verified
vars == <<phase, valid, changed, overwritten, verified>>

Init ==
    /\ phase = "prepare" /\ valid \in BOOLEAN
    /\ changed = FALSE /\ overwritten = FALSE /\ verified = FALSE
Decode ==
    /\ phase = "prepare"
    /\ phase' = IF valid \/ Fault = "replace" THEN "prepared" ELSE "failed"
    /\ UNCHANGED <<valid, changed, overwritten, verified>>
OtherCopy ==
    /\ ~changed /\ changed' = TRUE
    /\ UNCHANGED <<phase, valid, overwritten, verified>>
Write ==
    /\ phase = "prepared"
    /\ phase' = IF changed /\ Fault # "overwrite" THEN "failed" ELSE "written"
    /\ overwritten' = (changed /\ Fault = "overwrite")
    /\ UNCHANGED <<valid, changed, verified>>
ReadBack ==
    /\ phase = "written"
    /\ \E image, accepted \in BOOLEAN :
        /\ verified' = (image /\ ~changed /\ accepted)
        /\ phase' = IF verified' \/ Fault = "assume" THEN "applied" ELSE "failed"
    /\ UNCHANGED <<valid, changed, overwritten>>

Step == Decode \/ Write \/ ReadBack
Next == Step \/ OtherCopy
Spec == Init /\ [][Next]_vars /\ WF_vars(Step)
VerifiedImage == phase = "applied" => (valid /\ verified)
KeepNewCopy == ~overwritten
ValidSource == phase \in {"written", "applied"} => valid
CopyProgress == <> (phase \in {"failed", "applied"})
==========================================================================
