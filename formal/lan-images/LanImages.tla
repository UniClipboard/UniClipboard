----------------------------- MODULE LanImages -----------------------------
EXTENDS Naturals
CONSTANT Fault
VARIABLES need, peer, alternative, phase, valid, agreed, offered, wrote, received
vars == <<need, peer, alternative, phase, valid, agreed, offered, wrote, received>>

Init == /\ need \in {1,2}
        /\ peer \in {0,1,2}
        /\ alternative \in BOOLEAN
        /\ phase = "probe" /\ valid = TRUE /\ agreed = FALSE
        /\ offered = {} /\ wrote = {} /\ received = FALSE

Fixed == <<need,peer,alternative>>
Probe == /\ phase = "probe"
         /\ \/ /\ valid /\ peer >= need /\ agreed' = TRUE /\ phase' = "ready"
            \/ /\ agreed' = FALSE /\ phase' = IF alternative THEN "fallback" ELSE "done"
            \/ /\ Fault = "skip" /\ agreed' = FALSE /\ phase' = "ready"
         /\ UNCHANGED <<Fixed,valid,offered,wrote,received>>
Retire == /\ valid /\ phase \notin {"done","header"}
          /\ valid' = FALSE
          /\ UNCHANGED <<Fixed,phase,agreed,offered,wrote,received>>
Offer == /\ phase \in {"ready","fallback"}
         /\ IF valid \/ Fault = "retired"
               THEN /\ offered' = offered \cup {IF phase = "ready" THEN "lan" ELSE "other"}
                    /\ phase' = "header"
               ELSE /\ UNCHANGED offered /\ phase' = "done"
         /\ UNCHANGED <<Fixed,valid,agreed,wrote,received>>
Body == /\ phase = "header"
        /\ \/ /\ valid /\ wrote' = offered /\ phase' = "receipt"
           \/ /\ UNCHANGED wrote /\ phase' = "done"
        /\ UNCHANGED <<Fixed,valid,agreed,offered,received>>
Finish == /\ phase = "receipt"
          /\ \/ /\ phase' = "done" /\ received' \in BOOLEAN
             \/ /\ Fault = "replay" /\ alternative /\ "lan" \in wrote
                /\ phase' = "fallback" /\ received' = FALSE
          /\ UNCHANGED <<Fixed,valid,agreed,offered,wrote>>
Next == Probe \/ Retire \/ Offer \/ Body \/ Finish
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

Negotiated == "lan" \in offered => (agreed /\ peer >= need)
CurrentAtOffer == phase = "header" => valid
SingleOffer == offered # {"lan","other"}
ReceiptAfterWrite == received => wrote # {}
Settles == <>(phase = "done")
=============================================================================
