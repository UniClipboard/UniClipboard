-------------------------- MODULE Reapproval --------------------------
EXTENDS Naturals
CONSTANT Fault
Peers == {"A","B"}
Other(p) == Peers \ {p}
VARIABLE s
Start == [votes |-> {}, broken |-> FALSE, sent |-> {}, received |-> {},
          stopped |-> {}, withdrawn |-> {}, dialing |-> {}, proved |-> {},
          fresh |-> {}, granted |-> FALSE, invalid |-> FALSE, late |-> FALSE,
          repeated |-> FALSE, delayed |-> {}]
Init == s = Start
Vote(p) ==
    /\ ~s.broken /\ p \notin (s.votes \cup s.stopped)
    /\ s' = [s EXCEPT !.votes = @ \cup {p}]
Cut ==
    /\ ~s.granted /\ ~s.broken
    /\ s' = [s EXCEPT !.broken = TRUE]
\* A UI callback can arrive after the transport owner froze the first ballot.
LateVote(p) ==
    /\ s.broken /\ p \notin (s.votes \cup s.delayed)
    /\ s' = [s EXCEPT !.delayed = @ \cup {p},
               !.votes = IF Fault = "delayed" THEN @ \cup {p} ELSE @]
Notify(p) ==
    /\ s.broken /\ p \in s.votes /\ p \notin (s.sent \cup s.stopped)
    /\ s' = [s EXCEPT !.sent = @ \cup {p}]
Deliver(p) ==
    /\ p \notin (s.received \cup s.withdrawn) /\ Other(p) \subseteq s.sent
    /\ s' = [s EXCEPT !.received = @ \cup {p}]
\* Expiry, rejection or cancellation can race with delivery to either side.
Stop(p) ==
    /\ ~s.granted /\ p \notin s.stopped
    /\ s' = [s EXCEPT !.stopped = @ \cup {p}]
Withdraw(p) ==
    /\ Other(p) \subseteq s.stopped /\ p \notin s.withdrawn
    /\ s' = [s EXCEPT !.withdrawn = @ \cup {p}]
Reconnect(p) ==
    /\ p \in s.sent /\ p \notin (s.stopped \cup s.withdrawn \cup s.dialing)
    /\ p \in s.received \/ Fault = "one"
    /\ s' = [s EXCEPT !.dialing = @ \cup {p}, !.invalid = @ \/ s.votes # Peers]
Prove(p) ==
    /\ s.dialing = Peers /\ p \notin s.proved /\ Fault # "stall"
    /\ p \notin (s.stopped \cup s.withdrawn) \/ Fault = "late"
    /\ s' = [s EXCEPT !.proved = @ \cup {p},
             !.late = @ \/ p \in (s.stopped \cup s.withdrawn)]
FreshVote(p) ==
    /\ p \in s.proved /\ p \notin (s.stopped \cup s.withdrawn \cup s.fresh)
    /\ s' = [s EXCEPT !.fresh = @ \cup {p}]
Commit ==
    /\ ~s.granted /\ s.stopped = {} /\ s.proved = Peers
    /\ s.fresh = Peers \/ Fault = "reuse"
    /\ s' = [s EXCEPT !.granted = TRUE]
SecondCut ==
    /\ ~s.granted /\ s.proved = Peers /\ Fault = "loop"
    /\ s' = [s EXCEPT !.repeated = TRUE]
Recover == \E p \in Peers : Notify(p) \/ Deliver(p) \/ Reconnect(p) \/ Prove(p)
Next == (\E p \in Peers : Vote(p) \/ LateVote(p) \/ Stop(p) \/ Withdraw(p) \/ FreshVote(p))
        \/ Cut \/ Recover \/ Commit \/ SecondCut
Safe == Init /\ [][Next]_s
Frozen == s.votes \cap s.delayed = {}
Both == ~s.invalid
Once == ~s.repeated
Terminal == ~s.late
Fresh == s.granted => s.fresh = Peers
NoSecondGrant == ~s.granted
\* Stable session and authority, fair delivery, enough time for a handshake.
Progress == (s = [Start EXCEPT !.broken = TRUE, !.votes = Peers])
             /\ [][Recover]_s /\ WF_s(Recover)
Reprompt == <>(s.proved = Peers /\ s.fresh = {})
=======================================================================
