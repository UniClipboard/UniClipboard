-------------------------- MODULE NearbyLinks --------------------------
EXTENDS Naturals
CONSTANT Fault
Links == {1,2}
VARIABLE s
Start == [up |-> Links, seen |-> {}, selected |-> 0, closed |-> FALSE,
          proofs |-> 0, stale |-> FALSE, wrong |-> FALSE, commit |-> FALSE,
          generation |-> 1, owner |-> 1, queued |-> 0, obsolete |-> FALSE, conflict |-> FALSE, ambiguous |-> FALSE]
Init == s = Start
Observe(i) ==
 /\ i \in s.up /\ i \notin s.seen /\ ~s.closed
 /\ s' = [s EXCEPT !.seen = @ \cup {i}]
Conflict ==
 /\ s.seen = Links /\ s.proofs = 0 /\ ~s.closed
 /\ s' = [s EXCEPT !.conflict = TRUE]
Choose(i) ==
 /\ i \in s.seen /\ ~s.closed /\ s.selected = 0
 /\ s' = [s EXCEPT !.selected = i]
Lose(i) ==
 /\ i \in s.up
 /\ s' = [s EXCEPT !.up = @ \ {i}, !.seen = @ \ {i},
                   !.closed = @ \/ Fault = "stall"]
Close ==
 /\ ~s.closed
 /\ s' = [s EXCEPT !.closed = TRUE, !.seen = {}]
Reopen ==
 /\ s.closed /\ s.generation = 1
 /\ s' = [Start EXCEPT !.generation = 2, !.owner = 2, !.queued = s.queued,
             !.stale = s.stale, !.wrong = s.wrong, !.ambiguous = s.ambiguous]
Queue ==
 /\ s.queued = 0 /\ ~s.closed
 /\ s' = [s EXCEPT !.queued = s.generation]
Publish ==
 /\ s.queued # 0
 /\ s.queued = s.generation \/ Fault = "snapshot"
 /\ s' = [s EXCEPT !.obsolete = @ \/ s.queued # s.generation, !.queued = 0]
LateRegistration ==
 /\ s.generation = 2 /\ Fault = "overwrite"
 /\ s' = [s EXCEPT !.owner = 1]
Proof(i) ==
 /\ s.selected # 0 /\ ~s.closed
 /\ s.proofs = 0 \/ Fault = "double"
 /\ i = s.selected \/ Fault = "switch"
 /\ i \in s.seen \/ Fault = "late"
 /\ ~s.conflict \/ Fault = "hide"
 /\ s' = [s EXCEPT !.proofs = @ + 1, !.ambiguous = @ \/ s.conflict,
             !.stale = @ \/ i \notin s.up, !.wrong = @ \/ i # s.selected]
\* The bilateral exchange is an independent prerequisite.
Commit ==
 /\ s.proofs = 1 /\ ~s.closed /\ ~s.commit
 /\ s.selected \in s.up \/ Fault = "retire"
 /\ s' = [s EXCEPT !.commit = TRUE, !.stale = @ \/ s.selected \notin s.up]
Next == Queue \/ Publish \/ Close \/ Reopen \/ LateRegistration \/ Commit \/ Conflict
        \/ (\E i \in Links : Observe(i) \/ Choose(i) \/ Lose(i) \/ Proof(i))
Safe == Init /\ [][Next]_s
Single == s.proofs <= 1
Scoped == ~s.wrong
Current == ~s.stale
Unique == ~s.ambiguous
Owner == s.generation = s.owner
Published == ~s.obsolete
Step == Observe(2) \/ Choose(2) \/ Proof(2) \/ Commit
Progress == (s = Start) /\ [][Step \/ Lose(1)]_s /\ WF_s(Step)
Available == <>s.commit
NoContact == ~s.commit
=======================================================================
