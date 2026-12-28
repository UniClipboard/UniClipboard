------------------------------ MODULE Picker ------------------------------
EXTENDS Naturals
CONSTANT Fault
Peers == {1,2}
VARIABLES resolution, original, eligible, live, phase, current, sends, stale, expanded
vars == <<resolution, original, eligible, live, phase, current, sends, stale, expanded>>

\* eligible shrinks on grant replacement, revocation, or a policy change.
\* live may include a newly connected device outside the original set.
Init ==
    /\ resolution \in {"localOnly", "queued", "unknown", "noTargets"}
    /\ original \in SUBSET Peers
    /\ eligible = original /\ live = {}
    /\ phase = "picked" /\ current = TRUE
    /\ sends = 0 /\ stale = FALSE /\ expanded = FALSE

Commit ==
    /\ phase = "picked" /\ current
    /\ sends' = IF resolution = "queued" THEN 1 ELSE 0
    /\ phase' = IF original # {} /\
                   (resolution = "noTargets" \/
                    (Fault = "replay" /\ resolution = "queued") \/
                    (Fault = "guess" /\ resolution = "unknown"))
                THEN "waiting" ELSE "done"
    /\ UNCHANGED <<resolution, original, eligible, live, current, stale, expanded>>

Connect(p) ==
    /\ p \in Peers \ live
    /\ live' = live \cup {p}
    /\ UNCHANGED <<resolution, original, eligible, phase, current, sends, stale, expanded>>
Invalidate(p) ==
    /\ p \in eligible
    /\ eligible' = eligible \ {p}
    /\ UNCHANGED <<resolution, original, live, phase, current, sends, stale, expanded>>
\* One picker replacement, cancellation, timeout or explicit send wins.
Replace ==
    /\ current /\ current' = FALSE
    /\ UNCHANGED <<resolution, original, eligible, live, phase, sends, stale, expanded>>
Recover ==
    /\ phase = "waiting" /\ (current \/ Fault = "late")
    /\ LET targets == IF Fault = "widen" THEN live ELSE live \cap eligible
       IN  /\ targets # {}
           /\ expanded' = ~(targets \subseteq eligible)
    /\ phase' = "done" /\ sends' = sends + 1 /\ stale' = ~current
    /\ UNCHANGED <<resolution, original, eligible, live, current>>

Next == Commit \/ Replace \/ Recover \/ \E p \in Peers : Connect(p) \/ Invalidate(p)
Spec == Init /\ [][Next]_vars /\ WF_vars(Recover)
CurrentAttempt == ~stale
OriginalScope == ~expanded
AtMostOnce == sends <= 1
KnownOutcome == resolution = "unknown" => sends = 0
ReadyProgress == (phase = "waiting" /\ current /\ live \cap eligible # {})
                 ~> (phase = "done" \/ ~current \/ live \cap eligible = {})
============================================================================
