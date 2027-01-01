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
jq -e '[.scenarios[].suite | select(.)] | unique | length == 12' "$out/list.json" >/dev/null
check drop 0 plan desktop.drop --soak
jq -e '.scenarios | length == 1 and .[0].track == "interactive" and .[0].dataset == "empty" and (.[0].window | contains("20 warm cycles"))' "$out/drop.json" >/dev/null
check plan 0 plan desktop
jq -e '.scenarios | length == 6' "$out/plan.json" >/dev/null
check soak 0 plan desktop.idle --soak
jq -e '.scenarios[0].repetitions == 6 and .scenarios[0].dataset=="soak"' "$out/soak.json" >/dev/null
check gates 0 plan service.memory-gate,desktop.helper-memory,desktop.idle-memory
jq -e '[.scenarios[].limit_bytes] == [24000000,15000000,100000000] and
  all(.scenarios[]; .repetitions==1 and .warmup_rounds==0 and .default==false)' "$out/gates.json" >/dev/null
check imagegates 0 plan service.capture-memory,service.alloc-memory,service.sync-memory,service.sync-soak,service.auto-memory,service.auto-soak,service.text-memory,service.search-memory
jq -e '(.scenarios|length)==8 and all(.scenarios[]; (.platforms|sort)==["darwin","linux","windows"] and .repetitions==1 and .default==false)' "$out/imagegates.json" >/dev/null
check shortened 2 run service.memory-gate --quick
check helper-shortened 2 run desktop.helper-memory --quick
check clipboard 0 plan service.clipboard-latency
jq -e '.scenarios[0] | .platforms == ["darwin"] and .build_tags == ["unic_e2e"] and
  .default == false and .repetitions == 1 and .warmup_rounds == 0 and
  .median_limits_ms == {
    text_copy_to_request_ms:30, image_copy_to_request_ms:50, file_copy_to_request_ms:80,
    text_commit_to_write_ms:10, image_commit_to_write_ms:10, file_commit_to_write_ms:10,
    first_commit_to_write_ms:10
  } and
  .limit_bytes == null' "$out/clipboard.json" >/dev/null
check clipboard-shortened 2 run service.clipboard-latency --quick
check conflicting 2 plan engine --quick --soak
check affected 0 affected --base HEAD --add engine.retention
jq -e '[.scenarios[].id] | index("engine.retention") != null and index("sync.devices") == null' "$out/affected.json" >/dev/null
# Exercise automatic selection without relying on the user's current edits.
(
    mkdir "$out/fixture"
    cd "$out/fixture"
    git init -q
    git -c user.name=Fixture -c user.email=fixture@example.invalid -c commit.gpgSign=false commit -q --allow-empty -m baseline
    mkdir -p engine/internal/history app/desktop/internal/desktopui/internal/settings
    touch engine/internal/history/retention.go
    git add engine/internal/history/retention.go
    touch app/desktop/internal/desktopui/live_settings.go app/desktop/internal/desktopui/internal/settings/about.go unknown.go
    check automatic 0 affected --base HEAD
    jq -e '
      .unmatched == ["unknown.go"] and
      ([.scenarios[].id] == ["desktop.settings","engine.commit","engine.retention","service.alloc-memory","service.auto-memory","service.capture-memory","service.clipboard-latency","service.memory-gate","service.search-memory","service.sync-memory","service.text-memory"]) and
      all(.scenarios[]; ([.purpose,.metrics,.dataset,.track] | all(type=="string" and length>0))) and
      any(.scenarios[]; .id=="engine.retention" and .reasons==["engine/internal/history/retention.go"])
    ' "$out/automatic.json" >/dev/null
    mkdir -p app/desktop/internal/dropui
    touch app/desktop/internal/dropui/radar.go
    check drop-affected 0 affected --base HEAD
    jq -e 'any(.scenarios[]; .id=="desktop.drop" and .reasons==["app/desktop/internal/dropui/radar.go"])' "$out/drop-affected.json" >/dev/null
    mkdir -p app/desktop/cmd/unic-helper
    touch app/desktop/cmd/unic-helper/main.go
    check helper-affected 0 affected --base HEAD
    jq -e 'any(.scenarios[]; .id=="desktop.helper-memory" and .reasons==["app/desktop/cmd/unic-helper/main.go"])' "$out/helper-affected.json" >/dev/null
    mkdir -p internal/nativeboard
    touch internal/nativeboard/observe.go
    check clipboard-affected 0 affected --base HEAD
    jq -e 'any(.scenarios[]; .id=="service.clipboard-latency" and (.reasons | index("internal/nativeboard/observe.go")))' "$out/clipboard-affected.json" >/dev/null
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
# Synthetic report comparisons exercise strict equality and missing windows
# through the CLI on every OS. They do not count as native measurements.
# Panel comparisons use medians below 100 samples and signed Drop deltas.
jq 'def m($u;$n;$v): {unit:$u,rounds:3,n:$n,min:$v,median:$v,max:$v};
    .scenarios = [
      (.scenarios[0] | .id="desktop.quick-panel" | .track="both" | .dataset="standard" |
       .metrics={"production/standard/cold_ipc_to_visible_ms":m("ms";3;1400),
                 "interactive/standard/ipc_to_search_ready_ms":m("ms";30;250)}),
      (.scenarios[0] | .id="desktop.drop" | .track="interactive" | .dataset="empty" |
       .metrics={"interactive/empty/cold_first_frame_ms":m("ms";3;750),
                 "interactive/empty/warm_first_frame_ms":m("ms";60;150),
                 "interactive/empty/visible_delta_cpu":m("pp";3;8),
                 "interactive/empty/visible_delta_bytes":m("bytes";3;83886080),
                 "interactive/empty/retained_bytes":m("bytes";3;-1048576)})]' "$rep" >"$out/panels.json"
jq '.scenarios[].metrics |= with_entries(.value |=
    (if .unit=="ms" then .median+=100 elif .unit=="pp" then .median=9.6
     elif .median<0 then .median=4194304 else .median=92274688 end | .max=.median))' "$out/panels.json" >"$out/panels-at.json"
check panels-pass 0 compare "$out/panels.json" "$out/panels-at.json"
jq -e '.verdict=="no_regression_detected" and (.unassessed|length)==0 and (.metric_diffs|length)==7' "$out/panels-pass.json" >/dev/null
jq '.scenarios[].metrics[] |= (.median+=0.01 | .max=.median)' "$out/panels-at.json" >"$out/panels-over.json"
check panels-fail 3 compare "$out/panels.json" "$out/panels-over.json"
jq -e '.verdict=="regression" and (.findings|length)==7' "$out/panels-fail.json" >/dev/null
jq '.environment.os="darwin" | .environment.host_arch="arm64" |
    .scenarios[0] |= (.id="desktop.idle-memory" | .rounds=1 | .track="interactive" |
    .metrics={idle_peak_bytes:{unit:"bytes",rounds:1,n:1,min:99999999,median:99999999,max:99999999}})' "$rep" >"$out/under.json"
jq '.scenarios[0].metrics.idle_peak_bytes |= (.min=100000000|.median=100000000|.max=100000000)' "$out/under.json" >"$out/limit.json"
check absolute 3 compare "$out/under.json" "$out/limit.json"
check underlimit 0 compare "$out/under.json" "$out/under.json"
jq '.scenarios[0] |= (.id="desktop.helper-memory" | .track="production" | .dataset="empty" |
    .metrics.idle_peak_bytes |= (.min=14999999|.median=14999999|.max=14999999))' "$out/under.json" >"$out/helper-under.json"
jq '.scenarios[0].metrics.idle_peak_bytes |= (.min=15000000|.median=15000000|.max=15000000)' "$out/helper-under.json" >"$out/helper-limit.json"
check helper-verdict-under 0 compare "$out/helper-under.json" "$out/helper-under.json"
check helper-verdict-limit 3 compare "$out/helper-under.json" "$out/helper-limit.json"
jq 'del(.scenarios[0].metrics.idle_peak_bytes)' "$out/helper-under.json" >"$out/helper-missing.json"
check helper-verdict-missing 5 compare "$out/helper-missing.json" "$out/helper-missing.json"
jq 'def metric($unit;$n): {unit:$unit,rounds:1,n:1,min:$n,median:$n,max:$n};
    .scenarios[0] |= (.id="service.memory-gate" | .track="production+probe" |
    .metrics=(["startup","after_audit","connected_idle_sender","connected_idle_receiver",
    "send_sender","send_receiver","settle_0_30_sender","settle_0_30_receiver",
    "settle_30_50_sender","settle_30_50_receiver","offline","after_search","online"]
    | map({key:(.+"_peak_bytes"),value:metric("bytes";23999999)}) | from_entries)
    | .metrics.search_p95_us=metric("us";1000) | .metrics.recovery_ms=metric("ms";3000))' \
    "$out/under.json" >"$out/thirteen.json"
check thirteenwindows 0 compare "$out/thirteen.json" "$out/thirteen.json"
jq '.scenarios[0].metrics.online_peak_bytes |= (.min=24000000|.median=24000000|.max=24000000)' "$out/thirteen.json" >"$out/service-limit.json"
check strictservice 3 compare "$out/thirteen.json" "$out/service-limit.json"
jq -e '[.findings[].metric]==["online_peak_bytes"]' "$out/strictservice.json" >/dev/null
jq 'del(.scenarios[0].metrics.connected_idle_receiver_peak_bytes)' "$out/thirteen.json" >"$out/missing-windows.json"
check incomplete 5 compare "$out/missing-windows.json" "$out/missing-windows.json"
jq --slurpfile plan "$out/clipboard.json" '
    $plan[0].scenarios[0] as $w | .scenarios[0] |=
    (.id=$w.id | .track=$w.track | .dataset=$w.dataset | .metrics=($w.median_limits_ms +
      (["text","image","file"] | map({(.+"_transfer_ms"):5,(.+"_copy_to_readback_ms"):750}) | add) |
      map_values({unit:"ms",rounds:1,n:10,min:.,median:.,max:.}) |
      .first_commit_to_write_ms.n=5))' "$out/under.json" >"$out/clipboard-at.json"
check clipboard-equal 0 compare "$out/clipboard-at.json" "$out/clipboard-at.json"
jq -e '.verdict=="no_regression_detected" and (.metric_diffs|length)==13 and (.unassessed|length)==6' "$out/clipboard-equal.json" >/dev/null
jq '.scenarios[0].metrics.first_commit_to_write_ms |= (.median+=0.001|.max+=0.001)' "$out/clipboard-at.json" >"$out/clipboard-first-over.json"
check clipboard-first-limit 3 compare "$out/clipboard-at.json" "$out/clipboard-first-over.json"
jq -e '[.findings[].metric]==["first_commit_to_write_ms"]' "$out/clipboard-first-limit.json" >/dev/null
jq '.scenarios[0].metrics.first_commit_to_write_ms.n=4' "$out/clipboard-at.json" >"$out/clipboard-first-short.json"
check clipboard-first-incomplete 5 compare "$out/clipboard-first-short.json" "$out/clipboard-first-short.json"
for kind in text image file; do
    for interval in copy_to_request_ms commit_to_write_ms; do
        metric="${kind}_$interval"
        jq --arg metric "$metric" '.scenarios[0].metrics[$metric] |= (.median+=0.001|.max+=0.001)' \
            "$out/clipboard-at.json" >"$out/$metric-over.json"
        check "$metric-limit" 3 compare "$out/clipboard-at.json" "$out/$metric-over.json"
        jq -e --arg metric "$metric" '[.findings[].metric]==[$metric]' "$out/$metric-limit.json" >/dev/null
    done
done
jq '.scenarios[0].metrics.file_commit_to_write_ms.n=9' "$out/clipboard-at.json" >"$out/clipboard-incomplete.json"
check clipboard-incompatible 5 compare "$out/clipboard-incomplete.json" "$out/clipboard-incomplete.json"
jq 'del(.scenarios[0].metrics.file_copy_to_readback_ms)' "$out/clipboard-at.json" >"$out/clipboard-missing.json"
check clipboard-missing-control 5 compare "$out/clipboard-missing.json" "$out/clipboard-missing.json"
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
for _ in $(seq 1 600); do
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
