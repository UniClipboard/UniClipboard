-------------------------- MODULE Reauthorize --------------------------
EXTENDS Naturals, FiniteSets
CONSTANT Fault
VARIABLE s
D == "deleted"
K == "kept"
Peers == {D,K}
\* Roles are independent of device-ID order. Generation 0 is the old grant.
\* A single new request has its own ID. Link epochs 1,2 are not grant IDs.
Init ==
  s = [disk |-> [p \in Peers |-> "old"], ui |-> [p \in Peers |-> "idle"],
       removed |-> FALSE, requested |-> FALSE, prompts |-> 0,
       yes |-> {}, cut |-> {}, denied |-> FALSE, published |-> FALSE,
       q |-> {}, link |-> 1, down |-> {}, lost |-> "none", delayed |-> FALSE,
       proof |-> 0, ready |-> 0, received |-> FALSE, unsafe |-> FALSE]
Both == \A p \in Peers : s.disk[p] = "new"
Active == s.removed /\ ~s.denied /\ s.down = {} /\ s.cut = {}
Review == Active /\ s.link = 1 /\ ~s.published
\* The old authorization is revoked only on D. Old tickets cannot re-arm it.
Remove ==
  /\ ~s.removed
  /\ s' = [s EXCEPT !.removed = TRUE, !.disk[D] = "blocked"]
Reopen ==
  /\ Review /\ ~s.requested /\ s.disk[D] = "blocked"
  /\ s' = [s EXCEPT !.requested = TRUE, !.ui[D] = "request"]
\* Authenticated capability agreement and fresh LAN reachability precede UI.
Offer ==
  /\ Review /\ (s.ui[D] = "request" \/ (Fault = "nag" /\ ~s.requested))
  /\ "offer" \notin s.q
  /\ s' = [s EXCEPT !.q = @ \cup {"offer"}]
Show ==
  /\ "offer" \in s.q /\ s.link = 1 /\ s.cut = {}
  /\ (Review /\ s.ui[K] = "idle") \/ (Fault = "repeat" /\ s.denied /\ s.prompts = 1)
  /\ s.disk[K] = "old" /\ Fault # "oldGate"
  /\ s' = [s EXCEPT !.ui[K] = "ask", !.prompts = @ + 1,
                    !.q = (@ \ {"offer"}) \cup {"shown"},
                    !.disk[K] = IF Fault = "erase" THEN "blocked" ELSE @]
ShowD ==
  /\ Review /\ "shown" \in s.q /\ s.ui[D] = "request"
  /\ s' = [s EXCEPT !.ui[D] = "ask", !.q = @ \ {"shown"}]
Vote(p) ==
  /\ Review /\ s.ui[p] = "ask"
  /\ s' = [s EXCEPT !.ui[p] = "yes", !.yes = @ \cup {p}]
SendVote ==
  /\ Review /\ s.ui[D] = "yes" /\ "vote" \notin s.q
  /\ s' = [s EXCEPT !.q = @ \cup {"vote"}, !.ui[D] = "sent"]
Echo ==
  /\ Review /\ "vote" \in s.q
  /\ s.ui[K] = "yes" \/ (Fault = "oldConsent" /\ s.ui[K] = "ask")
  /\ s' = [s EXCEPT !.ui[K] = "echo", !.q = (@ \ {"vote"}) \cup {"echo"}]
Seal ==
  /\ (Review \/ (Fault = "lateVote" /\ s.ui[D] = "no" /\ s.denied /\ s.cut = {}))
  /\ "echo" \in s.q /\ s.ui[D] \in {"sent","no"} /\ s.ui[K] = "echo"
  /\ s' = [s EXCEPT !.disk[D] = "seal", !.ui[D] = "sealed", !.q = @ \ {"echo"}]
Publish ==
  /\ Review /\ (s.disk[D] = "seal" \/ (Fault = "early" /\ "echo" \in s.q))
  /\ s' = [s EXCEPT !.published = TRUE, !.q = @ \cup {"final"}]
\* K swaps the old grant and writes the new receipt in ONE transaction.
CommitK ==
  /\ "final" \in s.q /\ s.ui[K] = "echo" /\ s.link = 1
  /\ K \notin s.down /\ s.published
  /\ (K \notin s.cut /\ s.disk[K] = "old") \/ Fault = "staleFinal"
  /\ s' = [s EXCEPT !.disk[K] = "new", !.ui[K] = "done", !.q = @ \ {"final"}]
\* A fresh challenge and reply are abstracted by a proof tagged with link.
Proof ==
  /\ s.disk[K] = "new" /\ K \notin s.down /\ s.ready = 0
  /\ "proof" \notin s.q /\ s.proof # s.link
  /\ s' = [s EXCEPT !.q = @ \cup {"proof"}]
Promote ==
  /\ D \notin s.down /\ s.proof # s.link
  /\ "proof" \in s.q \/ (Fault = "sealOnly" /\ s.disk[D] = "seal")
  /\ s.disk[D] \in {"seal","new"} /\ D \notin s.cut
  /\ s' = [s EXCEPT !.disk[D] = "new", !.proof = s.link, !.q = @ \ {"proof"}]
\* Abstract the authenticated confirm/done plus bilateral readiness exchange.
Confirm ==
  /\ Both /\ s.down = {} /\ s.proof # 0 /\ s.ready = 0
  /\ s' = [s EXCEPT !.ready = s.proof]
Receive ==
  /\ (s.ready # 0 \/ (Fault = "oldData" /\ s.removed /\ s.disk[K] = "old"))
  /\ ~s.received
  /\ s' = [s EXCEPT !.received = TRUE,
           !.unsafe = ~(Both /\ s.ready = s.link /\ s.down = {} /\ s.cut = {})]
Deny(p) ==
  /\ Review /\ s.ui[p] \in {"request","ask","yes","sent"}
  /\ s' = [s EXCEPT !.denied = TRUE, !.ui[p] = "no"]
Expire ==
  /\ s.requested /\ ~s.denied /\ s.disk[D] # "new" /\ s.disk[D] # "revoked"
  /\ s' = [s EXCEPT !.denied = TRUE,
            !.disk[D] = IF @ = "seal" THEN "blocked" ELSE @]
\* Revocation or invalidation of the local source revision fences local writes.
\* A remote final already sent can still commit on the other side.
Cut(p) ==
  /\ s.requested /\ p \notin s.cut /\ p \notin s.down
  /\ s' = [s EXCEPT !.cut = @ \cup {p}, !.disk[p] = "revoked", !.ready = 0]
Drop(m) ==
  /\ m \in s.q /\ s.lost = "none"
  /\ s' = [s EXCEPT !.q = @ \ {m}, !.lost = m]
\* One duplicate can be delivered after either side has moved on.
Delay ==
  /\ "proof" \in s.q /\ ~s.delayed
  /\ s' = [s EXCEPT !.delayed = TRUE]
Crash(p) ==
  /\ s.link = 1 /\ s.requested /\ p \notin s.cut
  /\ s' = [s EXCEPT !.link = 2, !.down = {p}, !.q = {}, !.ready = 0,
            !.proof = 0, !.received = FALSE, !.ui = [i \in Peers |-> "idle"]]
Restart ==
  /\ s.down # {}
  /\ s' = [s EXCEPT !.down = {},
            !.disk[D] = IF Fault = "forget" /\ D \in s.down /\ @ = "seal" THEN "blocked" ELSE @]
\* A duplicate proof outlives the link. Discard unless bound to this epoch.
DeliverDelayed ==
  /\ s.delayed /\ s.link = 2 /\ s.down = {} /\ s.disk[D] = "seal"
  /\ s' = IF Fault = "replay"
          THEN [s EXCEPT !.disk[D] = "new", !.proof = 1, !.delayed = FALSE]
          ELSE [s EXCEPT !.delayed = FALSE]
Drive == Remove \/ Reopen \/ Offer \/ Show \/ ShowD \/ (\E p \in Peers : Vote(p))
         \/ SendVote \/ Echo \/ Seal \/ Publish \/ CommitK \/ Proof \/ Promote
         \/ Confirm \/ Receive \/ Restart
Step == Drive \/ DeliverDelayed \/ Delay \/ Expire \/ (\E m \in s.q : Drop(m))
        \/ (\E p \in Peers : Deny(p) \/ Cut(p) \/ Crash(p))
Safety == Init /\ [][Step]_s
\* No pre-commit failures in this progress slice. Afterwards, at most one
\* proof loss and one crash. A retransmission may use a fresh link.
Stable == Drive \/ (s.disk[K] = "new" /\
          (Drop("proof") \/ (\E p \in Peers : Crash(p))))
Progress == Init /\ [][Stable]_s /\ WF_s(Drive)
Restored == <>[](Both /\ s.ready = s.link /\ s.received)

ExplicitOnly == s.prompts > 0 => s.requested
OneReview == s.prompts <= 1
BothClicked == s.disk[D] \in {"seal","new"} => s.yes = Peers
KeepOld == s.removed /\ K \notin s.cut /\ s.disk[K] # "new" => s.disk[K] = "old"
WriteFirst == s.published /\ ~s.denied /\ D \notin s.cut => s.disk[D] \in {"seal","new"}
ReceiptRequired == s.disk[D] = "new" => s.disk[K] = "new" \/ K \in s.cut
NoResurrection == \A p \in s.cut : s.disk[p] = "revoked"
NoLateDecision == s.denied => s.disk[D] \notin {"seal","new"}
FreshProof == s.proof = 0 \/ s.proof = s.link
SafeAdmission == ~s.unsafe
NoInterrupted == ~(s.link = 2 /\ s.down = {} /\ s.disk[D] = "seal" /\ s.disk[K] = "old")
NoRecovery == ~(s.received /\ s.ready = 2 /\ s.lost = "proof" /\ Both /\ s.delayed)
NoRevokedFinal == ~("final" \in s.q /\ K \in s.cut /\ s.disk[K] = "revoked")
NoRejected == ~(s.denied /\ s.ui[K] = "no" /\ s.disk[K] = "old" /\ s.disk[D] = "blocked")
=============================================================================
