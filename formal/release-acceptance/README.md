# Release acceptance

Run `go run ./tools/formalcheck all release-acceptance` with the pinned
[Java and TLC versions](../README.md). The model starts with one ten-PR
batch in flight and four claims for the same source. CLI represents an independent product.
The native pair represents iOS and Android. A combined mobile receipt covers
both native platforms. Separate receipts cannot authorize the combined release.
Scope rejects cross-product admission under the crossProduct mutation.
The offline replay covers Desktop, HarmonyOS and exact job selection.

Check finishes the work. Record represents one successful serialized
ledger write. The durable record set must include every completed write.
Complete and Recover represent the batch finalizer and one manual repair.
Admit evaluates a fresh ledger read for a new result overlapping this
boundary. Build saves one immutable IPA. Upload has up to two attempts.
The first may fail before sending (0), succeed (1), or lose the response
after starting transmission (3). A lost response requires reconciliation.
Only the first outcome can be retried. A substituted IPA has identity 2.

CursorOwner, Gate, NoLoss, SameIPA and NoRepeat respectively exclude
erroneous cursor writes, early admission, lost records, substitution and
a second send after an ambiguous transmission. The corresponding mutations
are advance, early, lostWrite, substitute and repeat. Progress assumes
weak fairness, eventual repair and completion of the checks. A successful
upload or a stop for reconciliation after all admissions is terminal.

This bound abstracts a single ledger writer at a time. The
[batch replay](../../tools/ci/pr_batch_e2e.py) tests the writer group,
claim owners, joint precedence, supersession, earlier accepted sources,
recovery boundaries and run attempts. The
[upload replay](../../e2e/release/ios_flarerelease_test.py) exercises the
actual guard and candidate checks. The model makes no claim about remote
service availability or how quickly Apple lists a build.
