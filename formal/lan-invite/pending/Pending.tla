--------------------------- MODULE Pending ---------------------------
EXTENDS Naturals, FiniteSets
CONSTANT Fault
VARIABLE s
D == "deleted"
K == "kept"
Peers == {D,K}
Zero == [p \in Peers |-> 0]
\* Durable card counts and refusal fences are local. epoch names a live
\* review, not the stable peer key. owed, refused and clicks are observers.
Init ==
  s = [removed |-> FALSE, seen |-> FALSE, proof |-> 0, epoch |-> 1,
       cards |-> Zero, owed |-> {}, modal |-> FALSE, live |-> {},
       votes |-> {}, clicks |-> {}, blocked |-> {}, refused |-> {},
       reopened |-> {}, restarted |-> FALSE, cut |-> {}, down |-> {}, interrupted |-> FALSE,
       q |-> {}, lost |-> "none", late |-> 0, sealed |-> FALSE]
Online == s.down = {} /\ ~s.sealed
Current == Online /\ s.cut = {} /\ s.proof = s.epoch
Remove ==
  /\ ~s.removed
  /\ s' = [s EXCEPT !.removed = TRUE]
\* A new scan on startup, resume, reconnect or network change. Removal
\* alone supplies neither discovery nor the authenticated LAN challenge.
Scan ==
  /\ Online /\ s.removed /\ ~s.seen /\ s.cut = {}
  /\ s' = [s EXCEPT !.seen = TRUE]
Verify ==
  /\ Online /\ s.seen /\ s.cut = {} /\ s.proof = 0
  /\ s' = [s EXCEPT !.proof = s.epoch]
Offer ==
  /\ Current \/ (Fault = "unverified" /\ s.removed /\ Online /\ s.cut = {})
  /\ D \notin s.blocked /\ "offer" \notin s.q /\ K \notin s.live
  /\ Fault # "manual"
  /\ s' = [s EXCEPT !.q = @ \cup {"offer"}]
\* Consume only at the local revision. Repeated advertisements or messages
\* upsert the same peer row, never creating another badge or a modal.
Show(p) ==
  LET msg == IF p = K THEN "offer" ELSE "shown"
  IN /\ Online /\ msg \in s.q /\ p \notin s.blocked
     /\ p \notin s.cut \/ Fault = "revive"
     /\ s' = [s EXCEPT !.live = @ \cup {p}, !.owed = @ \cup {p},
               !.cards[p] = IF Fault = "append" THEN @ + 1 ELSE 1,
               !.modal = Fault = "popup",
               !.q = (@ \ {msg}) \cup (IF p = K THEN {"shown"} ELSE {})]
Resend ==
  /\ Current /\ K \in s.live /\ D \notin s.live
  /\ "shown" \notin s.q /\ K \notin s.blocked
  /\ s' = [s EXCEPT !.q = @ \cup {"shown"}]
\* Duplicate delivery while the same verified review is active.
Duplicate ==
  /\ Current /\ K \in s.live /\ "offer" \notin s.q
  /\ s' = [s EXCEPT !.q = @ \cup {"offer"}]
Allow(p) ==
  /\ Current /\ p \in s.live /\ p \notin s.votes
  /\ s' = [s EXCEPT !.votes = @ \cup {p}, !.clicks = @ \cup {p}]
\* Save a callback from this UI for delivery after the review changes.
Delay ==
  /\ Current /\ D \in s.live /\ s.late = 0
  /\ s' = [s EXCEPT !.late = s.epoch]
Late ==
  /\ Current /\ D \in s.live /\ 0 < s.late /\ s.late < s.epoch
  /\ s' = [s EXCEPT !.late = 0,
           !.votes = IF Fault = "stale" THEN @ \cup {D} ELSE @]
\* Handoff to M6 at the durable D seal. Echo is the retaining peer's
\* last cancellable boundary. No receipt or data access is granted here.
Echo ==
  /\ Current /\ D \in s.votes /\ K \in s.live /\ "echo" \notin s.q
  /\ K \in s.votes \/ Fault = "oldGrant"
  /\ s' = [s EXCEPT !.q = @ \cup {"echo"}]
Seal ==
  /\ Online /\ Fault # "stall" /\ "echo" \in s.q /\ D \in s.votes /\ D \notin s.cut
  /\ s' = [s EXCEPT !.sealed = TRUE, !.cards = Zero, !.owed = {}]
\* A local refusal survives a disconnected peer. Propagation can lag.
\* Bound to one refusal and explicit rearm per peer.
Reject(p) ==
  /\ Online /\ s.cards[p] = 1 /\ p \notin s.reopened
  /\ p # K \/ "echo" \notin s.q
  /\ s' = [s EXCEPT !.blocked = @ \cup {p}, !.refused = @ \cup {p},
           !.cards[p] = 0, !.owed = @ \ {p}, !.live = @ \ {p},
           !.votes = @ \ {p}]
Notify ==
  /\ Current /\ s.refused \subseteq s.blocked /\ s.refused # {}
  /\ s.blocked # Peers /\ "stop" \notin s.q /\ Fault # "silent"
  /\ s' = [s EXCEPT !.q = @ \cup {"stop"}]
Suppress ==
  /\ Online /\ "stop" \in s.q
  /\ s' = [s EXCEPT !.blocked = Peers, !.cards = Zero, !.owed = {},
            !.live = {}, !.votes = {}, !.q = @ \ {"stop"}]
\* Rearm only by the refusing owner. A new negotiated generation retires
\* the old channel (including delayed stop) before another challenge.
Rearm(p) ==
  /\ Online /\ s.cut = {} /\ p \in s.refused
  /\ s' = [s EXCEPT !.refused = @ \ {p}, !.reopened = @ \cup {p},
            !.blocked = IF Fault = "clearBoth" THEN {} ELSE s.refused \ {p},
            !.epoch = @ + 1, !.q = {}, !.seen = FALSE, !.proof = 0,
            !.live = {}, !.votes = {}, !.clicks = {}]
\* Channel retirement on crash or expiry invalidates both live tickets.
Interrupt(p) ==
  /\ Online /\ ~s.interrupted /\ s.seen
  /\ s' = [s EXCEPT !.interrupted = TRUE, !.epoch = @ + 1,
            !.down = IF p = "expiry" THEN {} ELSE {p},
            !.seen = FALSE, !.proof = IF Fault = "proof" THEN @ ELSE 0,
            !.live = {}, !.q = {}, !.clicks = {},
            !.votes = IF Fault = "remember" THEN @ ELSE {}]
Restart ==
  /\ s.down # {}
  /\ s' = [s EXCEPT !.down = {}, !.restarted = TRUE,
           !.blocked = IF Fault = "forgetNo" THEN @ \ s.down ELSE @,
           !.cards = IF Fault = "forgetCard" THEN Zero
                     ELSE IF Fault = "relist" /\ s.blocked = Peers
                     THEN [p \in Peers |-> 1] ELSE @]
Cut(p) ==
  /\ Online /\ s.removed /\ s.cut = {}
  /\ s' = [s EXCEPT !.cut = {p}, !.cards[p] = 0, !.owed = @ \ {p},
            !.live = @ \ {p}, !.votes = @ \ {p}]
Drop(m) ==
  /\ Online /\ s.lost = "none" /\ m \in s.q /\ m # "echo"
  /\ s' = [s EXCEPT !.lost = m, !.q = @ \ {m}]
Discover == Remove \/ Scan \/ Verify \/ Offer \/ Show(K) \/ Show(D) \/ Resend \/ Restart
Decide == Allow(D) \/ Allow(K) \/ Echo \/ Seal
Refuse == (\E p \in Peers : Reject(p)) \/ Notify \/ Suppress
Disturb == (\E p \in Peers \cup {"expiry"} : Interrupt(p)) \/ (\E m \in s.q : Drop(m))
Step == Discover \/ Decide \/ Refuse \/ Disturb \/ Duplicate \/ Delay \/ Late
        \/ (\E p \in Peers : Cut(p) \/ Rearm(p))
Safety == Init /\ [][Step]_s
\* Progress slices exclude endless duplicates, churn, revocation and silence
\* by the scheduler. Discover alone requires no user action.
Auto == Init /\ [][Discover \/ Disturb]_s /\ WF_s(Discover)
Accept == Init /\ [][Discover \/ Decide \/ Disturb]_s /\ WF_s(Discover \/ Decide)
Decline == Init /\ [][Discover \/ Refuse \/ Disturb]_s /\ WF_s(Discover \/ Refuse)
Visible == <>[](s.live = Peers /\ s.cards[D] = 1 /\ s.cards[K] = 1)
Handoff == <>s.sealed
Quiet == <>[](s.blocked = Peers /\ s.owed = {})

Verified == (s.live # {} \/ "offer" \in s.q) => s.seen /\ s.proof = s.epoch
OneReview == \A p \in Peers : s.cards[p] <= 1
InlineOnly == ~s.modal
Durable == \A p \in s.owed : s.cards[p] > 0
RefusalWins == s.refused \subseteq s.blocked /\ (s.refused = {} \/ ~s.sealed)
Silent == \A p \in s.blocked : s.cards[p] = 0 /\ p \notin s.live
FreshVotes == s.votes \subseteq s.clicks
BothClicked == s.sealed => s.clicks = Peers
FreshProof == s.proof \in {0,s.epoch}
NoResurrection == \A p \in s.cut : s.cards[p] = 0 /\ p \notin s.live
NoRestart == ~(s.restarted /\ s.owed = Peers /\ s.live = {} /\ s.proof = 0)
NoRearm == ~(s.reopened = Peers /\ s.sealed /\ s.late = 0 /\ s.clicks = Peers)
NoOfflineNo == ~(s.blocked = Peers /\ s.restarted /\ s.lost = "stop" /\ s.refused = {K} /\ s.owed = {})
NoLate == ~(s.late > 0 /\ s.epoch > s.late /\ s.live = Peers)
=======================================================================
