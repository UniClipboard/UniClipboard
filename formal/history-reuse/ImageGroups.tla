------------------------ MODULE ImageGroups ------------------------
EXTENDS Naturals, FiniteSets
CONSTANT Fault
VARIABLES members, originals, arrival, source, same, first
vars == <<members, originals, arrival, source, same, first>>

\* Three distinct originals, ordered by arrival. A and B can join.
\* C tests the first window boundary, source reuse and metadata changes.
Init == /\ members = {1} /\ originals = {1} /\ first = 0
        /\ arrival \in {2999,3000,3001}
        /\ source \in {"local","peer","channel"}
        /\ same \in BOOLEAN
Second == /\ originals = {1}
          /\ originals' = {1,2} /\ members' = {1,2}
          /\ first' = IF Fault = "renew" THEN 2000 ELSE first
          /\ UNCHANGED <<arrival, source, same>>
Join == arrival < first+3000 /\ (same \/ Fault = "ignoreSize")
        /\ (source = "channel" \/ Fault = "ignoreSource")
Third == /\ originals = {1,2}
         /\ originals' = IF Fault = "discard" THEN {1,3} ELSE {1,2,3}
         /\ members' = IF Join THEN members \cup {3} ELSE members
         /\ UNCHANGED <<arrival, source, same, first>>
Next == Second \/ Third
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)
Keep == 3 \in originals => Cardinality(originals) = 3
Window == 3 \in members => arrival < 3000
Distinct == 3 \in members => source = "channel"
Metadata == 3 \in members => same
Together == (3 \in originals /\ arrival = 2999 /\ source = "channel" /\ same) => 3 \in members
Done == <>(3 \in originals)
=====================================================================
