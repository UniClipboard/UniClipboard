---- MODULE Management ----
EXTENDS Naturals
CONSTANT Fault
VARIABLES phase, pending, live, peerOK, localOK, member, channel
vars == <<phase,pending,live,peerOK,localOK,member,channel>>
Init == /\ phase = "peer" /\ live = TRUE /\ pending = "none"
        /\ peerOK = FALSE /\ localOK = FALSE /\ member = FALSE /\ channel = FALSE
Approve == /\ live /\ phase = "peer" /\ pending = "none"
           /\ pending' = "remote" /\ peerOK' = TRUE
           /\ UNCHANGED <<phase,live,localOK,member,channel>>
Result == /\ phase = "peer" /\ (pending = "remote" \/ Fault = "auto")
          /\ phase' = "local" /\ member' = TRUE /\ pending' = "none"
          /\ UNCHANGED <<live,peerOK,localOK,channel>>
Authorize == /\ live /\ phase = "local" /\ pending = "none"
             /\ pending' = "commit" /\ localOK' = TRUE
             /\ UNCHANGED <<live,phase,member,peerOK,channel>>
Publish == /\ phase = "local" /\ (pending = "commit" \/ Fault = "implicit")
           /\ (live \/ Fault = "late")
           /\ channel' = TRUE /\ phase' = "done"
           /\ UNCHANGED <<pending,peerOK,localOK,live,member>>
Retire == /\ live /\ phase # "done" /\ live' = FALSE
          /\ UNCHANGED <<phase,pending,peerOK,localOK,member,channel>>
Next == Approve \/ Result \/ Authorize \/ Publish \/ Retire
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)
ExplicitPeer == member => peerOK
ExplicitLocal == channel => (localOK /\ member)
Fresh == channel => live
Terminates == <>(channel \/ ~live)
SuccessWitness == ~channel
====
