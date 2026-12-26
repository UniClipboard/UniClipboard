----------------------------- MODULE LanInvite -----------------------------
EXTENDS Naturals, FiniteSets
CONSTANT Fault
Peers == {"A", "B"}
Rounds == 1..2
Sources == Peers \cup {"manual"}
VARIABLES n, pending, live, source, proven, signed, votes, sealed, grants, ready,
          revoked, trust, declined, tail, lan, down, records
v == <<n, pending, live, source, proven, signed, votes, sealed, grants, ready,
       revoked, trust, declined, tail, lan, down, records>>

Init ==
    /\ n = 0 /\ pending = {} /\ live = {} /\ source = "manual"
    /\ proven = FALSE /\ signed = {} /\ votes = {} /\ sealed = FALSE
    /\ grants = {} /\ ready = FALSE /\ revoked = {} /\ trust = Peers
    /\ declined = FALSE /\ tail = TRUE /\ lan = TRUE /\ down = {} /\ records = 1

\* Concurrent proposals compete for one slot per verified pair.
\* Admission is abstractly serialized. A losing proposal has no effect.
Propose(s) ==
    /\ n < 2 /\ live = {} /\ revoked = {} /\ down = {} /\ lan /\ grants # Peers
    /\ s \notin pending
    /\ s = "manual" \/ (tail /\ (~declined \/ Fault = "spam"))
    /\ pending' = pending \cup {s}
    /\ UNCHANGED <<n,live,source,proven,signed,votes,sealed,grants,ready,
                   revoked,trust,declined,tail,lan,down,records>>

Offer(s) ==
    /\ s \in pending
    /\ pending' = IF Fault = "parallel" THEN pending \ {s} ELSE {}
    /\ n < 2 /\ revoked = {} /\ down = {} /\ lan /\ grants # Peers
    /\ live = {} \/ (Fault = "parallel" /\ s # source)
    /\ s = "manual" \/ (tail /\ (~declined \/ Fault = "spam"))
    /\ n' = n + 1 /\ live' = live \cup {n+1} /\ source' = s
    /\ UNCHANGED <<proven,signed,votes,sealed,grants,ready,revoked,
                   trust,declined,tail,lan,down,records>>

\* Successful proof stands for a live LAN socket matching the stored key.
Proof ==
    /\ live # {} /\ ~proven /\ revoked = {} /\ lan /\ down = {}
    /\ proven' = TRUE
    /\ UNCHANGED <<n,pending,live,source,signed,votes,sealed,grants,ready,
                   revoked,trust,declined,tail,lan,down,records>>

\* Keep the original click as a history witness, even after expiry.
Click(p) ==
    /\ proven /\ ~sealed /\ revoked = {} /\ <<p,n>> \notin signed
    /\ signed' = signed \cup {<<p,n>>}
    /\ UNCHANGED <<n,pending,live,source,proven,votes,sealed,grants,ready,
                   revoked,trust,declined,tail,lan,down,records>>

Voters == {t[1] : t \in votes}
Callback(p,r) ==
    /\ proven /\ ~sealed /\ revoked = {} /\ <<p,r>> \in signed
    /\ p \notin Voters /\ (r = n \/ Fault = "stale")
    /\ votes' = votes \cup {<<p,r>>}
    /\ UNCHANGED <<n,pending,live,source,proven,signed,sealed,grants,ready,
                   revoked,trust,declined,tail,lan,down,records>>

Confirm ==
    /\ proven /\ ~sealed /\ revoked = {}
    /\ Voters = Peers \/ (Fault = "single" /\ votes # {}) \/ Fault = "implicit"
    /\ sealed' = TRUE
    /\ UNCHANGED <<n,pending,live,source,proven,signed,votes,grants,ready,
                   revoked,trust,declined,tail,lan,down,records>>

\* Local writes are independent. Revocation invalidates queued work.
Write(p) ==
    /\ sealed /\ p \notin grants /\ (revoked = {} \/ Fault = "revision")
    /\ grants' = grants \cup {p}
    /\ records' = IF Fault = "newRecord" THEN records + 1 ELSE records
    /\ UNCHANGED <<n,pending,live,source,proven,signed,votes,sealed,ready,
                   revoked,trust,declined,tail,lan,down>>

\* After restart two durable grants still require fresh reciprocal proof.
Connect ==
    /\ ~ready /\ lan /\ down = {} /\ revoked = {} /\ Fault # "stall"
    /\ (grants = Peers /\ (sealed \/ live = {}))
       \/ (Fault = "early" /\ grants # {} /\ sealed)
    /\ ready' = TRUE
    /\ UNCHANGED <<n,pending,live,source,proven,signed,votes,sealed,grants,
                   revoked,trust,declined,tail,lan,down,records>>

Clear ==
    /\ pending' = {} /\ live' = {} /\ proven' = FALSE /\ votes' = {} /\ sealed' = FALSE
    /\ ready' = FALSE
Keep == UNCHANGED <<pending,live,proven,votes,sealed,ready>>
Persistent == UNCHANGED <<n,source,signed,grants,revoked,records>>

Expire ==
    /\ live # {} /\ ~ready /\ Clear /\ Persistent
    /\ UNCHANGED <<trust,declined,tail,lan,down>>
Reject ==
    /\ proven /\ ~sealed /\ revoked = {} /\ Clear /\ Persistent
    /\ declined' = TRUE
    /\ trust' = IF Fault = "lostTrust" THEN {} ELSE trust
    /\ UNCHANGED <<tail,lan,down>>
Revoke(p) ==
    /\ p \notin revoked /\ revoked' = revoked \cup {p}
    /\ trust' = trust \ {p} /\ grants' = grants \ {p} /\ ready' = FALSE
    /\ UNCHANGED <<n,pending,live,source,proven,signed,votes,sealed,
                   declined,tail,lan,down,records>>
TailChange ==
    /\ tail' = ~tail
    /\ IF tail /\ ~proven /\ (live = {} \/ source # "manual") THEN Clear ELSE Keep
    /\ Persistent /\ UNCHANGED <<trust,declined,lan,down>>
LinkChange ==
    /\ lan' = ~lan /\ Persistent
    /\ IF Fault = "keepReady" /\ ready THEN Keep ELSE Clear
    /\ UNCHANGED <<trust,declined,tail,down>>
Crash(p) ==
    /\ p \notin down /\ down' = down \cup {p}
    /\ Clear /\ Persistent /\ UNCHANGED <<trust,declined,tail,lan>>
Restart(p) ==
    /\ p \in down /\ down' = down \ {p}
    /\ Keep /\ Persistent /\ UNCHANGED <<trust,declined,tail,lan>>

Step ==
    \/ \E s \in Sources : Propose(s) \/ Offer(s)
    \/ Proof \/ Confirm \/ Connect
    \/ \E p \in Peers : Click(p) \/ Write(p) \/ (\E r \in Rounds : Callback(p,r))
Next ==
    \/ Step \/ Expire \/ Reject \/ TailChange \/ LinkChange
    \/ \E p \in Peers : Revoke(p) \/ Crash(p) \/ Restart(p)

NoDuplicateInvitation == Cardinality(live) <= 1
NoInvitationSpam == declined /\ live # {} => source = "manual"
NoStaleApproval == \A t \in votes : t[2] = n /\ t \in signed
NoImplicitAuthorization == sealed => proven /\ votes # {}
MutualApproval == (sealed => Voters = Peers) /\ (ready => grants = Peers)
RevocationWins == grants \cap revoked = {} /\ (ready => revoked = {})
PreserveExistingTrust == trust = Peers \ revoked
NoDuplicateDevice == records = 1
SessionCurrent == ready => lan /\ down = {}
\* Stable, compatible peers, automatic proposals only, both users consent.
Stable == Step /\ "manual" \notin pending' /\ (live' # {} => source' # "manual")
ProgressSpec == Init /\ [][Stable]_v /\ WF_v(Stable)
EventuallyReady == <>ready
=============================================================================
