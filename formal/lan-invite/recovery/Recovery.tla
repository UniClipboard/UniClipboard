--------------------------- MODULE Recovery ---------------------------
EXTENDS Naturals, FiniteSets
\* Check shared module selection on the isolated acceptance PR.
CONSTANT Fault
P == {"A","B"}
Other(p) == IF p = "A" THEN "B" ELSE "A"
Eligible == {"grant","sealed"}
VARIABLES base, d, epoch, q, sent, bad, losses
v == <<base,d,epoch,q,sent,bad,losses>>

\* base is a history witness. A seal represents a durable record of BOTH
\* final confirmations, bound to the same identity, revision and scope.
Initial == {<<"grant","grant">>, <<"grant","sealed">>, <<"sealed","grant">>,
            <<"grant","missing">>, <<"missing","grant">>}
Device(s) == [disk |-> s, phase |-> "idle", proof |-> 0, tries |-> 0]
Gate(p) == d[p].phase = "ready" /\ d[p].disk = "grant" /\ d[p].proof = epoch
Init ==
    /\ base \in Initial
    /\ d = [p \in P |-> Device(IF p = "A" THEN base[1] ELSE base[2])]
    /\ epoch = 1 /\ q = {} /\ sent = 0 /\ bad = FALSE /\ losses = 0
CanResume == \A i \in 1..2 : base[i] \in Eligible
Up(x) == x.phase # "down"
Allowed(x) == x.disk \in Eligible \/ (Fault = "implicit" /\ x.disk = "missing")
Frame(k,e,t) == [kind |-> k, gen |-> e, attempt |-> t]
Target(k) == IF k \in {"open","resume","confirm","dataA"} THEN "B" ELSE "A"
Update(p,x) == d' = [d EXCEPT ![p] = x]
Hold == UNCHANGED <<base,epoch,sent,bad,losses>>

\* The lower identity A owns one retry budget per authenticated link.
\* Each attempt retransmits the current step, never a new user invitation.
Send ==
    LET a == d["A"]
        k == IF a.phase = "confirm" THEN "confirm"
             ELSE IF a.disk = "grant" THEN "open" ELSE "resume"
        m == Frame(k,epoch,a.tries + 1)
    IN
    /\ a.phase \in {"idle","confirm"} /\ Allowed(a)
    /\ a.tries < 2 \/ Fault = "spin"
    /\ Cardinality(q) < 2 /\ m \notin q
    /\ Update("A",[a EXCEPT !.tries = IF @ < 2 THEN @ + 1 ELSE @])
    /\ q' = q \cup {m}
    /\ sent' = IF sent < 5 THEN sent + 1 ELSE sent
    /\ UNCHANGED <<base,epoch,bad,losses>>

\* Atomic receive and response enqueue. A retained frame models duplication.
\* New writes happen only with the local seal and a remote grant.
Apply(m,dup) ==
    LET k == m.kind
        p == Target(k)
        x == d[p]
        same == m.gen = epoch \/ Fault = "stale"
        admit == /\ same /\ Up(x)
                 /\ x.phase # "closed" \/ Fault \in {"revive","restart"}
                 /\ Allowed(x) \/ (Fault = "revive" /\ x.disk = "revoked")
        open == admit /\ k \in {"open","resume"} /\ (k = "open" \/ x.disk = "grant")
        proof == admit /\ k = "proof" /\ x.phase = "idle"
        finish == admit /\ k = "confirm" /\ x.phase \in {"proven","ready"}
        done == admit /\ k = "done" /\ x.phase = "confirm"
        reply == IF open THEN (IF Fault = "silentProof" /\ epoch = 2 THEN "none" ELSE "proof")
                 ELSE IF finish /\ Fault # "lostDone"
                 THEN "done" ELSE "none"
        left == IF dup \/ (Fault = "retainRejected" /\ k = "open" /\ x.disk = "missing")
                THEN q ELSE q \ {m}
        tag == IF Fault = "coalesce" THEN 0 ELSE m.attempt
        out == IF reply = "none" THEN left ELSE left \cup {Frame(reply,m.gen,tag)}
        y == IF open THEN [x EXCEPT !.disk = "grant", !.proof = m.gen,
                               !.phase = IF @ = "ready" \/ Fault = "early" THEN "ready" ELSE "proven"]
             ELSE IF proof THEN [x EXCEPT !.disk = "grant", !.proof = m.gen,
                                  !.phase = "confirm",
                                  !.tries = IF Fault = "budget" THEN @ ELSE 0]
             ELSE IF finish \/ done THEN [x EXCEPT !.phase = "ready",
                                         !.proof = IF Fault = "dropProof" THEN 0 ELSE m.gen]
             ELSE x
    IN
    /\ Cardinality(out) <= 2 /\ q' = out
    /\ Update(p,y)
    /\ bad' = (bad \/ (m.kind \in {"dataA","dataB"} /\ Up(x)
                  /\ (Gate(p) \/ Fault = "localOnly") /\ same
                  /\ (x.disk # "grant" \/ x.phase # "ready" \/ m.gen # epoch)))
    /\ UNCHANGED <<base,epoch,sent,losses>>

Drop(m) == q' = q \ {m} /\ UNCHANGED <<base,d,epoch,sent,bad,losses>>
Crash(p) ==
    /\ Up(d[p])
    /\ Update(p,[d[p] EXCEPT !.phase = "down", !.proof = 0,
                  !.disk = IF Fault = "forget" /\ @ = "grant" THEN "missing"
                           ELSE IF Fault = "loseCommit" /\ @ = "grant" THEN "sealed" ELSE @])
    /\ Hold /\ UNCHANGED q
Restart(p) ==
    /\ ~Up(d[p])
    /\ Update(p,[d[p] EXCEPT !.phase = "closed"])
    /\ Hold /\ UNCHANGED q
Revoke(p) ==
    /\ Up(d[p]) /\ d[p].disk # "revoked"
    /\ Update(p,[d[p] EXCEPT !.phase = "closed", !.disk = "revoked", !.proof = 0])
    /\ Hold /\ UNCHANGED q

\* Abstract event supplied by the transport after reconnect and new proof.
\* Preserves queued frames, resets volatile state, never creates consent.
Fresh ==
    /\ epoch = 1 /\ (\A p \in P : Up(d[p]))
    /\ epoch' = 2 /\ sent' = 0
    /\ d' = [p \in P |-> Device(IF Fault = "downgrade" /\ d[p].disk = "grant"
                               THEN "sealed" ELSE d[p].disk)]
    /\ UNCHANGED <<base,q,bad,losses>>

\* A data marker contains no payload. The sender uses its local gate.
\* The receiver independently checks its own gate when the marker arrives.
SendData(p) ==
    LET m == Frame(IF p = "A" THEN "dataA" ELSE "dataB",epoch,0) IN
    /\ Gate(p) /\ m \notin q /\ Cardinality(q) < 2
    /\ q' = q \cup {m} /\ UNCHANGED d /\ Hold

Drain == \E m \in q : Apply(m,FALSE)
Clean == Send \/ Drain
Noise == \E m \in q : Drop(m) \/ Apply(m,TRUE)
Next ==
    \/ Clean \/ Noise \/ Fresh
    \/ \E p \in P : Crash(p) \/ Restart(p) \/ Revoke(p) \/ SendData(p)

FreshProof == \A p \in P : d[p].proof \in {0,epoch}
NoExpansion == \A p \in P :
    (IF p = "A" THEN base[1] ELSE base[2]) = "missing" => d[p].disk # "grant"
NoForgottenGrant == \A p \in P :
    (IF p = "A" THEN base[1] ELSE base[2]) = "grant" => d[p].disk # "missing"
ReadyWithProof == \A p \in P : d[p].phase = "ready" =>
    d[p].proof = epoch /\ d[p].disk = "grant" /\ d[Other(p)].disk # "sealed"
Bounded == sent <= 4
SafeAdmission == ~bad
NoInFlightAfterRemoval == \A m \in q :
    (m.kind = "dataA" /\ m.gen = epoch /\ Gate("B")) => d["A"].disk # "revoked"
KeepGrant == [][\A p \in P : d[p].disk = "grant" =>
                    d'[p].disk \in {"grant","revoked"}]_v
NoResurrection == [][\A p \in P : d[p].disk = "revoked" => d'[p].disk = "revoked"]_v

\* The bad prefix can contain arbitrary drops, crashes and reordering.
\* After Fresh the transport drains without further losses. No human input.
Prefix == Clean \/ Noise \/ Fresh \/ (\E p \in P : Crash(p) \/ Restart(p))
Recover == IF epoch = 1 THEN Prefix ELSE Clean
Fair == SF_v(Fresh) /\ WF_v(Send) /\ WF_v(Drain) /\ (\A p \in P : WF_v(Restart(p)))
Unstable == Init /\ [][Recover]_v /\ Fair
Done == \A p \in P : Gate(p)
Converge == <>(epoch = 2 /\ q = {} /\ (IF CanResume THEN Done ELSE (\A p \in P : ~Gate(p))) /\ ~ENABLED Send)


Full == Init /\ [][Next]_v
EventuallyUp == <>[](\A p \in P : Up(d[p]))
Spec == Unstable /\ EventuallyUp
\* A stale frame cannot reopen a closed pre-crash session.
ClosedUntilFresh == [][\A p \in P :
    d[p].phase = "closed" /\ epoch' = epoch => d'[p].phase \in {"closed","down"}]_v
NoRemoteLag == \A p \in P : Gate(p) => d[Other(p)].disk # "revoked"
BothDown == \A p \in P : ~Up(d[p])
NoRestartWitness == ~(<>(BothDown /\ <>(epoch = 2 /\ Done)))
NoWake == Init /\ [][Prefix /\ epoch' = 1]_v /\ EventuallyUp /\
          WF_v(Send) /\ WF_v(Drain) /\ (\A p \in P : WF_v(Restart(p)))
NoWakeGoal == CanResume => <>Done

LateDrop == /\ \E m \in q : q' = q \ {m}
            /\ losses' = losses + 1 /\ UNCHANGED <<base,d,epoch,sent,bad>>
LossStep(n) == Recover \/ (epoch = 2 /\ losses < n /\ LateDrop)
OneLoss == Init /\ [][LossStep(1)]_v /\ Fair /\ EventuallyUp
TwoLosses == Init /\ [][LossStep(2)]_v /\ Fair /\ EventuallyUp
BothGrants == Spec /\ (base = <<"grant","grant">>)
Partial == Spec /\ (base \in {<<"grant","sealed">>, <<"sealed","grant">>})
Missing == Spec /\ ~CanResume
===========================================================================
