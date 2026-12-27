-------------------------- MODULE Negotiation --------------------------
CONSTANT Fault
P == {"A","B"}
Other(p) == IF p = "A" THEN "B" ELSE "A"

\* One authenticated Tailcat session. capable includes a registered local
\* handler. hello records even a legacy hello with no invitation bit.
VARIABLES capable, hello, advertised, decided, links, retired, sent
v == <<capable,hello,advertised,decided,links,retired,sent>>
Init ==
    /\ capable \in SUBSET P
    /\ hello = {} /\ advertised = {} /\ decided = {}
    /\ links = {} /\ retired = {} /\ sent = {}
Hello(p) ==
    /\ p \notin hello
    /\ hello' = hello \cup {p}
    /\ advertised' = IF p \in capable THEN advertised \cup {p} ELSE advertised
    /\ UNCHANGED <<capable,decided,links,retired,sent>>
Negotiate(p) ==
    /\ hello = P /\ p \notin decided
    /\ decided' = decided \cup {p}
    /\ links' = IF p \in capable /\ Fault # "disable"
                   /\ (Other(p) \in advertised \/ Fault = "ignoreRemote")
                THEN links \cup {p} ELSE links
    /\ UNCHANGED <<capable,hello,advertised,retired,sent>>
\* Replacement or close invalidates this local handle. A delayed callback
\* still holds the handle. The peer need not have observed closure yet.
Retire(p) ==
    /\ p \in decided \ retired
    /\ retired' = retired \cup {p}
    /\ UNCHANGED <<capable,hello,advertised,decided,links,sent>>
Send(p) ==
    /\ p \in links \ sent
    /\ p \notin retired \/ Fault = "staleSend"
    /\ sent' = sent \cup {p}
    /\ UNCHANGED <<capable,hello,advertised,decided,links,retired>>
Next == \E p \in P : Hello(p) \/ Negotiate(p) \/ Retire(p) \/ Send(p)

Safety == Init /\ [][Next]_v
Agreement == links = (IF capable = P THEN decided ELSE {})
\* Check at write admission. Retiring later does not undo a valid send.
CurrentOnly == [][(sent' \ sent) \subseteq (links \ retired)]_v
NoExchange == sent # P
NoMixed == ~(capable # {} /\ capable # P /\ decided = P /\ links = {})
========================================================================
