---------------------------- MODULE Lifecycle ----------------------------
EXTENDS Recovery
\* One Tailcat-trusted pair, one scoped approval. leader is the first
\* reviewer. A always owns reconnect retries, regardless of review order.
VARIABLES leader, ui, wire, clicks, finals, saved, alarm, synced
extra == <<leader,ui,wire,clicks,finals,saved,alarm,synced>>
all == <<v,extra>>
L == leader
R == Other(L)
Start ==
    /\ leader \in P /\ ui = [p \in P |-> "idle"] /\ wire = "empty"
    /\ clicks = {} /\ finals = {} /\ saved = {} /\ alarm = "off" /\ synced = FALSE
    /\ base = <<"missing","missing">> /\ d = [p \in P |-> Device("missing")]
    /\ epoch = 1 /\ q = {} /\ sent = 0 /\ bad = FALSE /\ losses = 0
Reviewing == wire # "end"
KeepMeta == UNCHANGED <<leader,alarm,synced>>
\* One outstanding logical message on the authenticated review stream.
\* The first prompt requires a compatible session and successful LAN proof.
Hint(p) ==
    /\ wire = "empty" /\ ui[p] = "idle"
    /\ ui' = [ui EXCEPT ![p] = "hint"]
    /\ UNCHANGED <<wire,clicks,finals,saved,v>> /\ KeepMeta
Invite ==
    /\ wire = "empty" /\ (\E p \in P : ui[p] = "hint")
    /\ ui' = [ui EXCEPT ![L] = "review"] /\ wire' = "offer"
    /\ UNCHANGED <<clicks,finals,saved,v>> /\ KeepMeta
Offer ==
    /\ wire = "offer" /\ ui[R] \in {"idle","hint"}
    /\ ui' = [ui EXCEPT ![R] = "review"] /\ wire' = "votes"
    /\ UNCHANGED <<clicks,finals,saved,v>> /\ KeepMeta
Click(p) ==
    /\ Reviewing /\ ui[p] = "review"
    /\ ui' = [ui EXCEPT ![p] = "yes"] /\ clicks' = clicks \cup {p}
    /\ UNCHANGED <<wire,finals,saved,v>> /\ KeepMeta
\* L sends its vote. R receives it and echoes the agreed scope only after
\* its own click. This first echo alone is NOT a durable confirmation.
Vote ==
    /\ wire = "votes" /\ (ui[L] = "yes" \/ Fault = "skipClick")
    /\ wire' = "vote" /\ UNCHANGED <<ui,clicks,finals,saved,v>> /\ KeepMeta
Echo ==
    /\ wire = "vote" /\ ui[R] = "yes"
    /\ wire' = "echo" /\ finals' = {R}
    /\ UNCHANGED <<ui,clicks,saved,v>> /\ KeepMeta
\* L durably records both confirmations before publishing the final echo.
Seal ==
    /\ wire = "echo" \/ (wire = "vote" /\ Fault = "premature")
    /\ wire' = "stored" /\ finals' = finals \cup {L} /\ saved' = {L}
    /\ Update(L,[d[L] EXCEPT !.disk = "sealed"])
    /\ UNCHANGED <<ui,clicks,base,epoch,q,sent,bad,losses>> /\ KeepMeta
Publish ==
    /\ wire = "stored" \/ (wire = "echo" /\ Fault = "publishFirst")
    /\ wire' = "final" /\ UNCHANGED <<ui,clicks,finals,saved,v>> /\ KeepMeta
\* R accepts only the live matching final. Its local durable receipt and
\* grant are one transaction. L still has only a seal at this point.
Commit ==
    /\ wire = "final" /\ wire' = "end"
    /\ Update(R,[d[R] EXCEPT !.disk = "grant"])
    /\ saved' = saved \cup {R}
    /\ UNCHANGED <<ui,clicks,finals,base,epoch,q,sent,bad,losses>> /\ KeepMeta
\* An interrupted stream retires its remaining frame. A single seal cannot
\* manufacture the missing peer confirmation. The old stream never resumes.
Abort ==
    /\ Reviewing /\ wire' = "end"
    /\ IF wire = "final" /\ Fault = "orphan"
       THEN Update(L,[d[L] EXCEPT !.disk = "grant"]) ELSE UNCHANGED d
    /\ UNCHANGED <<ui,clicks,finals,saved,base,epoch,q,sent,bad,losses>> /\ KeepMeta
Reject(p) ==
    /\ Reviewing /\ ui[p] = "review"
    /\ ui' = [ui EXCEPT ![p] = "denied"] /\ wire' = "end"
    /\ UNCHANGED <<clicks,finals,saved,v>> /\ KeepMeta
Replay ==
    /\ Fault = "replay" /\ wire = "end" /\ saved = {L}
    /\ wire' = "final" /\ UNCHANGED <<ui,clicks,finals,saved,v>> /\ KeepMeta
Review == (\E p \in P : Hint(p)) \/ Invite \/ Offer \/ (\E p \in P : Click(p)) \/ Vote \/ Echo \/ Seal \/ Publish \/ Commit

\* Failure detector signals a stale socket on restart. Exhaustion starts a
\* separate delayed timer, even if the network never changes.
Exhausted == d["A"].phase \in {"idle","confirm"} /\ d["A"].tries = 2
Broken == \E p \in P : d[p].phase = "closed"
Need == ~Reviewing /\ epoch = 1 /\ Allowed(d["A"]) /\ (Exhausted \/ Broken)
Clock(a,b) ==
    /\ Need /\ alarm = a /\ alarm' = b
    /\ UNCHANGED <<v,leader,ui,wire,clicks,finals,saved,synced>>
Arm == Clock("off","waiting") /\ (Fault # "noTimer" \/ Broken)
Tick == Clock("waiting","due")
Wake ==
    /\ Need /\ (alarm = "due" \/ Fault = "bypass")
    /\ Fresh /\ alarm' = "off"
    /\ UNCHANGED <<leader,ui,wire,clicks,finals,saved,synced>>
\* Observe actual reception of a current marker, not just local ready.
Receive(m,dup) ==
    /\ Apply(m,dup)
    /\ synced' = (synced \/ (m.kind \in {"dataA","dataB"} /\ m.gen = epoch /\ Gate(Target(m.kind))))
    /\ alarm' = IF d'["A"].phase # d["A"].phase /\ Fault # "oldAlarm"
                THEN "off" ELSE alarm
    /\ UNCHANGED <<leader,ui,wire,clicks,finals,saved>>
Take == \E m \in q : Receive(m,FALSE)
Drive == /\ ~Reviewing
         /\ Take \/ Arm \/ Tick \/ Wake
            \/ ((Send \/ (\E p \in P : Restart(p))) /\ UNCHANGED extra)
Disturb == /\ ~Reviewing
           /\ (\E m \in q : Receive(m,TRUE))
              \/ ((\E p \in P : Crash(p) \/ Revoke(p) \/ SendData(p)) /\ UNCHANGED extra)
              \/ ((\E m \in q : Drop(m)) /\ UNCHANGED extra)
NextLife == Replay \/ (\E p \in P : Reject(p)) \/ Review \/ Abort \/ Drive \/ Disturb
Safety == Start /\ [][NextLife]_all
Evidence == saved # {} => finals = P /\ clicks = P
PublishAfterWrite == wire = "final" => L \in saved /\ d[L].disk = "sealed"
ResetTimer == [][d'["A"].phase # d["A"].phase /\ d'["A"].phase \in {"confirm","ready"}
                 => alarm' = "off"]_all
NoOrphanGrant == \A p \in P : d[p].disk = "grant" => saved = P
AfterTimer == [][epoch' # epoch => alarm = "due"]_all
NoReplay == [][wire = "end" => wire' = "end" /\ UNCHANGED <<clicks,finals,saved>>]_all
\* Reliable approval, then any losses/crashes in the first generation.
\* No new faults after wake, no revoke. The users do not click again.
Fail == /\ ~Reviewing /\ epoch = 1
        /\ ((\E m \in q : Drop(m)) \/ (\E p \in P : Crash(p)))
        /\ UNCHANGED extra
Tx == /\ ~synced /\ Done /\ SendData("A") /\ UNCHANGED extra
ProgressStep == Review \/ Drive \/ Fail \/ Tx
FairLife ==
    /\ WF_all(Review) /\ WF_all(Take) /\ WF_all(Arm) /\ WF_all(Tick)
    /\ WF_all(Wake) /\ WF_all(Tx)
    /\ WF_all(~Reviewing /\ Send /\ UNCHANGED extra)
    /\ \A p \in P : WF_all(~Reviewing /\ Restart(p) /\ UNCHANGED extra)
LossyLife == Start /\ [][ProgressStep]_all /\ FairLife /\ EventuallyUp
ProgressLife == LossyLife /\ SF_all(Take)
Connected == <>[]Done
Recovered == <>[](Done /\ q = {} /\ synced)
NoExhaustedPath == ~(<>(Exhausted /\ q = {} /\ epoch = 1 /\ alarm = "due"
                        /\ <>(epoch = 2 /\ synced /\ Done)))
NoFullPath == ~(<>(saved = P /\ d[L].disk = "sealed" /\
                    <>(BothDown /\ ~synced /\ <>(epoch = 2 /\ synced /\ Done /\ <>(d["B"].disk = "revoked")))))
SilentStep == Review \/ Drive \/ Tx \/
    (~Reviewing /\ epoch = 1 /\ (\E m \in q : Drop(m)) /\ UNCHANGED extra)
Silent == Start /\ [][SilentStep]_all /\ FairLife /\ SF_all(Take)
NoInterruptedSeal == ~(~Reviewing /\ epoch = 2 /\ saved = {L} /\ d[R].disk = "missing")
===========================================================================
