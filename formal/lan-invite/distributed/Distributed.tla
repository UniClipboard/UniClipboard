--------------------------- MODULE Distributed ---------------------------
EXTENDS Naturals, FiniteSets, Sequences
CONSTANT Fault, Limit
P == {"A","B"}
Other(p) == IF p = "A" THEN "B" ELSE "A"
Kinds == {"hint","offer","vote","ack","deny"}
VARIABLES d, q
vars == <<d,q>>

\* Only the owning device reads its record. clicks, writes and prompts
\* are history witnesses, never inputs to the protocol.
Empty == [id |-> 0, phase |-> "idle", disk |-> 0, blocked |-> FALSE,
          clicks |-> {}, writes |-> {}, prompts |-> <<>>]
Init == d = [p \in P |-> Empty] /\ q = {}
Prompt(x,r) == [x EXCEPT !.phase = "review", !.id = r,
                         !.prompts = Append(@,r)]
Local(p,y) == d' = [d EXCEPT ![p] = y] /\ UNCHANGED q
Active(x) == x.phase \in {"review","yes","written","ready"}
Online(x) == x.phase \notin {"down","removed"}

\* A is the lower verified identity. B can trigger A but never allocate
\* another auto round. Only a deliberate manual retry can start round 2.
Start == d["A"].id = 0 /\ Online(d["A"]) /\ Local("A",Prompt(d["A"],1))
Retry == Limit = 2 /\ d["A"].id = 1 /\ Online(d["A"])
         /\ Local("A",Prompt(d["A"],2))
Approve(p) ==
    LET x == d[p] IN
    /\ x.phase = "review"
    /\ Local(p,[x EXCEPT !.phase = "yes", !.clicks = @ \cup {x.id}])
Reject(p) ==
    LET x == d[p] IN
    /\ x.phase = "review"
    /\ Local(p,[x EXCEPT !.phase = "denied", !.blocked = TRUE])
Expire(p) ==
    /\ Active(d[p]) /\ d[p].phase # "ready"
    /\ Local(p,[d[p] EXCEPT !.phase = "closed"])
Remove(p) ==
    /\ Online(d[p])
    /\ Local(p,[d[p] EXCEPT !.phase = "removed", !.disk = 0, !.blocked = TRUE])
Crash(p) ==
    LET x == d[p] IN
    /\ Online(x)
    /\ Local(p,[x EXCEPT !.phase = "down",
                 !.disk = IF Fault = "volatile" THEN 0 ELSE @])
Restart(p) ==
    /\ d[p].phase = "down"
    /\ Local(p,[d[p] EXCEPT !.phase = IF d[p].id = 0
                                     THEN "idle" ELSE "closed"])

\* Unordered bounded queue. Copies of an identical frame are represented
\* by a delivery retaining the frame. Messages outlive their sender.
CanSend(p,k) ==
    LET x == d[p] IN
    CASE k = "hint" -> p = "B" /\ x.phase = "idle"
      [] k = "offer" -> p = "A" /\ x.phase \in {"review","yes"}
                         /\ ~(Fault = "lostRetryOffer" /\ x.id = 2)
      [] k = "vote" -> x.phase = "yes"
      [] k = "ack" -> x.phase \in {"written","ready"}
                       /\ ~(Fault = "noAck" /\ p = "B")
      [] k = "deny" -> x.phase = "denied"
Send(p,k) ==
    LET m == [src |-> p, kind |-> k, id |-> d[p].id] IN
    /\ CanSend(p,k) /\ m \notin q /\ Cardinality(q) < 2
    /\ q' = q \cup {m} /\ UNCHANGED d
Drop(m) == q' = q \ {m} /\ UNCHANGED d

Receive(x,m) ==
    CASE ~Online(x) -> IF Fault = "resurrect" /\ x.phase = "removed"
                         /\ m.kind = "ack" /\ m.id = x.id
                      THEN [x EXCEPT !.disk = x.id] ELSE x
      [] OTHER ->
        IF m.kind = "hint" THEN
            IF x.id = 0 THEN Prompt(x,1) ELSE x
        ELSE IF m.kind = "offer" THEN
            IF (m.id > x.id /\ (m.id # 1 \/ ~x.blocked))
               \/ (m.id = x.id /\ Fault = "replay" /\ x.phase = "review")
               \/ (m.id = 1 /\ x.blocked /\ Fault = "nag")
            THEN Prompt(x,m.id) ELSE x
        ELSE IF m.id # x.id /\ ~((Fault = "stale" /\ m.kind = "vote")
                                      \/ (m.kind = "ack" /\
                                          (Fault = "oldAck" \/
                                           (Fault = "oldReady" /\ x.phase = "written"))))
        THEN x
        ELSE IF m.kind = "deny" THEN
            IF Active(x) THEN [x EXCEPT !.phase = "closed"] ELSE x
        ELSE IF Fault = "needVote" /\ m.kind = "ack" /\ x.phase = "yes" THEN x
        ELSE IF x.phase = "yes" \/ (Fault = "skip" /\ x.phase = "review")
        THEN [x EXCEPT !.disk = x.id, !.writes = @ \cup {x.id},
              !.phase = IF m.kind = "ack" \/ Fault = "early"
                        THEN "ready" ELSE "written"]
        ELSE IF x.phase = "written" /\ m.kind = "ack"
        THEN [x EXCEPT !.phase = "ready"]
        ELSE x

Deliver(m,copy) ==
    LET p == Other(m.src) IN
    /\ d[p].phase # "down"
    /\ d' = [d EXCEPT ![p] = Receive(@,m)]
    /\ q' = IF copy THEN q ELSE q \ {m}

Network ==
    \/ \E p \in P, k \in Kinds : Send(p,k)
    \/ \E m \in q : Drop(m) \/ Deliver(m,TRUE) \/ Deliver(m,FALSE)
Next ==
    \/ Network \/ Start \/ Retry
    \/ \E p \in P : Approve(p) \/ Reject(p) \/ Expire(p) \/ Remove(p)
                    \/ Crash(p) \/ Restart(p)

OnePrompt == \A p \in P : LET t == d[p].prompts IN
    \A i,j \in DOMAIN t : i < j => t[i] < t[j]
NoRepeatAfterDeny == \A p \in P :
    d[p].blocked /\ d[p].id = 1 => d[p].phase # "review"
BothClicked == \A p \in P : d[p].writes \subseteq (d["A"].clicks \cap d["B"].clicks)
AckRequired == \A p \in P : d[p].phase = "ready" =>
    d[p].disk = d[p].id /\ d[p].id \in d[Other(p)].writes
Durable == \A p \in P : IF d[p].phase = "removed" THEN d[p].disk = 0
                         ELSE d[p].writes # {} => d[p].disk # 0

\* Once conditions stabilize, continuously retry enabled sends, drain
\* every queued frame, and assume willing users. No further faults.
Drain == \E m \in q : Deliver(m,FALSE)
Clean == Start \/ Drain \/ (\E p \in P : Approve(p) \/ Restart(p))
         \/ (\E p \in P, k \in Kinds : Send(p,k))
Fair ==
    /\ WF_vars(Start)
    /\ \A p \in P : WF_vars(Approve(p)) /\ WF_vars(Restart(p))
    /\ \A p \in P, k \in Kinds : SF_vars(Send(p,k))
    /\ \A p \in P, k \in Kinds, r \in 0..Limit :
        LET m == [src |-> p, kind |-> k, id |-> r] IN
        WF_vars(m \in q /\ Deliver(m,FALSE))
Done == \A p \in P : d[p].phase = "ready"
Progress == Init /\ [][Clean]_vars /\ Fair
EventuallyReady == <>Done

\* Faulty first round, then explicit retry on A and a reliable suffix.
\* Old frames survive the transition and either peer can still be down
\* at the end of round 1. A must restart before it can initiate Retry.
RecoverStep ==
    IF d["A"].id = 2 THEN Clean
    ELSE Network \/ Start \/ Retry
         \/ (\E p \in P : Approve(p) \/ Crash(p) \/ Restart(p) \/ Expire(p))
Recovery == Init /\ [][RecoverStep]_vars /\ Fair
AfterRetry == [](d["A"].id = 2 => <>Done)

\* Deliberately over-strong claims. Probe what an ACK can actually prove.
PeerStillOnline == \A p \in P : d[p].phase = "ready" =>
                    d[Other(p)].phase # "down"
PeerStillGranted == \A p \in P : d[p].phase = "ready" =>
                     d[Other(p)].disk # 0
Lossy == Init /\ [][Clean \/ (\E m \in q : Drop(m))]_vars /\ Fair

\* Negative reachability probe to rule out vacuity of conditional progress.
PartialCrash == \E p \in P :
    d[p].phase = "down" /\ d[p].disk = 1 /\ d[Other(p)].disk = 0
NoRecoveryWitness == ~(<>(PartialCrash /\ <>(d["A"].id = 2 /\ Done)))

WithoutRetry == Init /\ [][Clean \/ (\E p \in P :
                  d[p].phase = "written" /\ Crash(p))]_vars /\ Fair
===========================================================================
