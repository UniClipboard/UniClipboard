#!/usr/bin/env bash
# Drive the real Make recipes with synthetic Go output and a controllable tee exit.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
umask 077
mkdir -p "${DEVLOOP_RESOURCE_OUT:-.cache}"
out=$(mktemp -d "${DEVLOOP_RESOURCE_OUT:-.cache}/make-pipelines.XXXXXXXX")
out=$(cd "$out" && pwd)
echo "$out"
git rev-parse HEAD > "$out/revision"
shasum -a 256 Makefile e2e/make-pipelines.sh > "$out/inputs"
work=$(mktemp -d)
work=$(cd "$work" && pwd)
trap 'rm -rf "$work"' EXIT
cat > "$work/go" <<'CHILD'
#!/bin/sh
set -eu
if [ "$1" = build ]; then exit 0; fi
test "$1" = test
if [ -e calls ]; then stage=2; set -- $SECOND; else stage=1; set -- $FIRST; fi
echo "$stage" >> calls
if [ "$FAULT" = empty ]; then exit 0; fi
while [ "$#" -gt 0 ]; do
    name=$1
    verdict=PASS
    if [ "$FAULT" = skip ] && [ "$#" = 1 ]; then verdict=SKIP; fi
    case "$name" in */*) printf '    ' ;; esac
    echo "--- $verdict: $name (0.01s)"
    shift
done
if [ "$stage" = "$FAULT" ]; then
    echo 'FAIL after partial success'
    exit 23
fi
CHILD
REAL_TEE=$(command -v tee)
export REAL_TEE LC_ALL=C
cat > "$work/tee" <<'LOGGER'
#!/bin/sh
"$REAL_TEE" "$@" || exit $?
if [ "${FAULT:-}" = tee ]; then exit 31; fi
LOGGER
chmod 700 "$work/go" "$work/tee"
export PATH="$work:$PATH"
failed=0
check() {
    local target=$1 first=$2 second=${3:-} stages=1 fault rc dir log calls expected
    local faults=(none skip empty tee 1)
    if [[ -n $second ]]; then stages=2; faults+=(2); fi
    dir="$work/$target"
    mkdir "$dir"
    cp Makefile "$dir/"
    # Keep the previous successful log in place for the skipped-child check.
    for fault in "${faults[@]}"; do
        rm -f "$dir/calls"
        rc=0
        log="$out/$target-$fault.log"
        (cd "$dir" && FIRST="$first" SECOND="$second" FAULT="$fault" \
            make "$target" BASELINE_SRC=. UC_WEBSITE=.) > "$log" 2>&1 || rc=$?
        calls=0
        if [[ -f $dir/calls ]]; then calls=$(wc -l < "$dir/calls"); fi
        if [[ $fault = none ]]; then
            if (( rc != 0 || calls != stages )); then failed=1; fi
        else
            expected=1
            if [[ $fault = 2 ]]; then expected=2; fi
            if (( rc == 0 || calls != expected )); then failed=1; fi
            case $fault in
                empty) if grep -q -- '^[[:space:]]*--- PASS:' "$log"; then failed=1; fi ;;
                skip) grep -q -- '--- SKIP:' "$log" || failed=1 ;;
                tee) grep -q 'Error 31' "$log" || failed=1 ;;
                *) grep -q 'Error 23' "$log" &&
                   grep -q '^FAIL after partial success$' "$log" &&
                   rg -q --hidden '^FAIL after partial success$' "$dir/.cache" || failed=1 ;;
            esac
        fi
        printf '%s fault=%s calls=%d exit=%d\n' "$target" "$fault" "$calls" "$rc" | tee -a "$out/results"
    done
}
check sync-observability-e2e 'TestSyncObservability TestSyncObservabilityFaults TestSyncConnectionLogs'
check sync-path-e2e 'TestPassivePaths TestPassivePaths/direct TestPassivePaths/derp' \
    'TestTailcatReconnectAfterListenerRestart TestTailcatSameRelayPeerIsolation'
check logs-export-e2e TestLogsExport
check service-lifecycle-e2e TestServiceLifecycle
check service-lifecycle-bench TestServiceLifecycleResources
check web-interop-e2e 'TestBrowserInterop TestBrowserInterop/page-to-unic TestBrowserInterop/unic-to-page'
check transfer-e2e 'TestCLI TestCLI/temporary-transfer TestCLI/transfer-code TestCLI/send-to-device'
(cd "$out" && shasum -a 256 revision inputs results ./*.log > SHA256SUMS)
exit "$failed"
