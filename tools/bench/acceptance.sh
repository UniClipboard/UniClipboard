#!/bin/sh
# End-to-end CLI contract. Requires jq and shasum. No desktop or lab access.
set -eu
cd "$(dirname "$0")/../.."
mkdir -p .cache/bench
out=$(mktemp -d "$PWD/.cache/bench/acceptance-XXXXXXXX")
echo "$out"
bin=./bench
check() {
    name=$1
    expected=$2
    shift 2
    code=0
    "$bin" "$@" --json >"$out/$name.json" 2>"$out/$name.stderr" || code=$?
    printf '%s %s\n' "$name" "$code" >>"$out/exit-codes"
    test "$code" = "$expected"
    jq -se 'length == 1 and .[0].schema_version == 1 and (.[0].status | length > 0)' "$out/$name.json" >/dev/null
}

check list 0 list
cp .cache/bench/unic-bench "$out/unic-bench"
bin=$out/unic-bench
jq -e '[.scenarios[].suite | select(.)] | unique | length == 11' "$out/list.json" >/dev/null
check plan 0 plan desktop
jq -e '.scenarios | length == 6' "$out/plan.json" >/dev/null
check soak 0 plan desktop.idle --soak
jq -e '.scenarios[0].repetitions == 6 and .scenarios[0].dataset=="soak"' "$out/soak.json" >/dev/null
check conflicting 2 plan engine --quick --soak
check affected 0 affected --base HEAD --add engine.retention
jq -e '[.scenarios[].id] | index("engine.retention") != null and index("sync.devices") == null' "$out/affected.json" >/dev/null
# Exercise automatic selection without relying on the user's current edits.
(
    mkdir "$out/fixture"
    cd "$out/fixture"
    git init -q
    git -c user.name=Fixture -c user.email=fixture@example.invalid -c commit.gpgSign=false commit -q --allow-empty -m baseline
    mkdir -p engine/internal/history app/desktop/internal/desktopui
    touch engine/internal/history/retention.go
    git add engine/internal/history/retention.go
    touch app/desktop/internal/desktopui/live_settings.go unknown.go
    check automatic 0 affected --base HEAD
    jq -e '
      .unmatched == ["unknown.go"] and
      ([.scenarios[].id] == ["desktop.settings","engine.commit","engine.retention"]) and
      all(.scenarios[]; ([.purpose,.metrics,.dataset,.track] | all(type=="string" and length>0))) and
      any(.scenarios[]; .id=="engine.retention" and .reasons==["engine/internal/history/retention.go"])
    ' "$out/automatic.json" >/dev/null
)
check revision 2 run engine.selection --candidate invalid~benchmark~revision --output "$out"
check invalid 2 run --suite invalid
check mismatch 2 run --suite fg-interactive --track production
check unavailable 4 run sync.devices
check measured 0 run engine.selection --output "$out"
dir=$(jq -r .artifacts.directory "$out/measured.json")
(cd "$dir" && shasum -a 256 -c SHA256SUMS) >"$out/verified"
rep=$dir/candidate.json
jq -e '.scenarios[0].metrics.select_1_allocs | .n == 3 and .p95 == null' "$rep" >/dev/null
check render 0 render "$rep" --out "$out/offline.html"
grep -q select_1_allocs "$out/offline.html"
check equal 0 compare "$rep" "$rep"
jq -e '.verdict == "unassessed"' "$out/equal.json" >/dev/null
jq '.scenarios[0].track="different"' "$rep" >"$out/different.json"
check incompatible 5 compare "$rep" "$out/different.json"
echo '{"scenarios":{"engine.selection":{"max_median":{"select_1_allocs":0}}}}' >"$out/budget.json"
check exceeded 3 compare "$rep" "$rep" --budget "$out/budget.json"
jq -e '.verdict=="regression" and (.findings|length)>0' "$out/exceeded.json" >/dev/null
"$bin" run engine.retention --output "$out/interrupted" --json >"$out/interrupted.json" 2>"$out/interrupted.stderr" &
pid=$!
for i in $(seq 1 600); do
    if test -s "$out/interrupted.stderr"; then break; fi
    sleep 0.1
done
kill -TERM "$pid"
code=0
wait "$pid" || code=$?
printf 'interrupted %s\n' "$code" >>"$out/exit-codes"
test "$code" = 1
jq -e '.complete==false and .status=="failed" and .artifacts.manifest!=null' "$out/interrupted.json" >/dev/null
(cd "$out" && shasum -a 256 ./*.json exit-codes verified offline.html >SHA256SUMS)
echo PASS
