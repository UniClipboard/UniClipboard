# Two-host evidence

[Real](../real/README.md#twohost-comparison) owns live execution. Copy
[the inventory](../real/lab.twohost.example.toml) to a private file.
Retain the node names and select the authorized Windows SSH alias.
Plan without contacting either host. Confirm the lab permissions and
disposable profiles before running the second command.

```sh
go run ./e2e/real plan --lab "$REAL_LAB"
python3 -B e2e/run.py run real sync --lab-ready
```

The run builds once, checks explicit approval and policy, verifies the
72 CLI and 18 HTML deliveries, restarts both services and checks
revocation and cleanup. HTML uses the local API. It proves ordered
plain-text and HTML exports. Native rich-text rendering requires its
own acceptance. Keep the failed manifest if a stage fails. Use a fresh
run directory for the next attempt.

## Historical replay

Use [the original evidence](../../docs/exec/baselines/0004-2026-11-10-cli-twohost/)
with the offline reader. Keep its original files intact.

```sh
python3 -B e2e/twohost/summarize.py MANIFEST --output REPORT.md
```

For an audit of the previous controller, open the
[frozen instructions](https://github.com/UniClipboard/UniClipboard/blob/266952ef88e0e4dc94a6b7775560cc119b52cfbe/e2e/twohost/README.md).
Use the archived run's actual source revision and binaries to reproduce
its CLI dialect. The old profile recovery command belongs to that revision.

### Transfer matrix comparison

```sh
python3 -B e2e/twohost/compare.py TWOHOST/manifest.json REAL/public/manifest.json > comparison.json
```

Use matched revisions and binaries. The reader compares each export with
its own input because the generators use different seeds. It pairs 72
submit-through-export timings and validates the additional 18 HTML
deliveries separately. Missing input returns 2. Invalid evidence returns
1. An older report without export digests or history IDs can be rendered
but cannot certify equivalence. A shared host cannot prove physical parity.
