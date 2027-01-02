--------------------- MODULE Acceptance ---------------------
EXTENDS Naturals
CONSTANT Fault
Products == {"cli", "ios", "android", "mobile"}
Covers(p) == IF p = "mobile" THEN {"ios", "android"} ELSE {p}
VARIABLES batch, cursor, checked, recorded, done, admitted, artifact, sent, tries
Verified(p) == \E q \in recorded : Covers(p) \subseteq Covers(q)
vars == <<batch, cursor, checked, recorded, done, admitted, artifact, sent, tries>>
Init ==
  /\ batch = "running" /\ cursor = 0
  /\ checked = {} /\ recorded = {} /\ done = {} /\ admitted = {}
  /\ artifact = 0 /\ sent = 0 /\ tries = 0

Check(p) ==
  /\ p \notin checked /\ checked' = checked \cup {p}
  /\ UNCHANGED <<batch, cursor, recorded, done, admitted, artifact, sent, tries>>
Record(p) ==
  /\ p \in checked \ done
  /\ done' = done \cup {p}
  /\ recorded' = IF Fault = "lostWrite" THEN {p} ELSE recorded \cup {p}
  /\ cursor' = IF Fault = "advance" THEN 1 ELSE cursor
  /\ UNCHANGED <<batch, checked, admitted, artifact, sent, tries>>
Complete ==
  /\ batch \in {"running", "recovering"}
  /\ batch' \in (IF batch = "running" THEN {"passed", "failed"} ELSE {"passed"})
  /\ cursor' = IF batch' = "passed" THEN 1 ELSE cursor
  /\ UNCHANGED <<checked, recorded, done, admitted, artifact, sent, tries>>
Recover ==
  /\ batch = "failed" /\ batch' = "recovering"
  /\ UNCHANGED <<cursor, checked, recorded, done, admitted, artifact, sent, tries>>
Admit(p) ==
  /\ p \notin admitted
  /\ Verified(p) \/ (Fault = "crossProduct" /\ recorded # {})
  /\ batch = "passed" \/ Fault = "early"
  /\ admitted' = admitted \cup {p}
  /\ UNCHANGED <<batch, cursor, checked, recorded, done, artifact, sent, tries>>
Build ==
  /\ "ios" \in admitted /\ artifact = 0 /\ artifact' = 1
  /\ UNCHANGED <<batch, cursor, checked, recorded, done, admitted, sent, tries>>
Upload ==
  /\ artifact = 1 /\ (sent = 0 \/ (sent = 3 /\ Fault = "repeat")) /\ tries < 2
  /\ tries' = tries + 1
  /\ sent' \in (IF tries = 0 THEN {0, 1, 3} ELSE IF Fault = "substitute" THEN {2} ELSE {artifact})
  /\ UNCHANGED <<batch, cursor, checked, recorded, done, admitted, artifact>>
Next == (\E p \in Products : Check(p) \/ Record(p) \/ Admit(p)) \/ Complete \/ Recover \/ Build \/ Upload
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)
CursorOwner == (cursor = 1) <=> (batch = "passed")
Gate == admitted # {} => batch = "passed"
Scope == \A p \in admitted : Verified(p)
NoLoss == done = recorded
NoRepeat == [][sent = 3 => sent' = 3]_vars
SameIPA == sent = 0 \/ (sent \in {1,3} /\ artifact = 1 /\ "ios" \in admitted)
Progress == <>(admitted = Products /\ sent \in {1,3})
=============================================================
