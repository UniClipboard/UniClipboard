#!/bin/sh
# Explicit opt-in. Supply two idle SSH nodes with Go installed.
set -eu
mac=${1:?macOS node}
win=${2:?Windows node}
root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"
work=$(mktemp -d)
echo "Evidence: $work"
config=$(git rev-parse --path-format=absolute --git-common-dir)/pool.toml
mkdir -p "$work/src/tools/dev/pool"
cp pool "$work/src"
cp tools/dev/pool/worker.py "$work/src/tools/dev/pool"
cd "$work/src"
git init -q
ln -s "$config" .git/pool.toml
cat > main.go <<'GO'
package main

import (
    "crypto/sha256"
    "fmt"
    "os"
    "path/filepath"
    "runtime"
    "time"
)

func main() {
    input, err := os.ReadFile("main.go")
    if err != nil { panic(err) }
    receipt := fmt.Sprintf("%s %s %s %x\n", os.Getenv("UNIC_POOL_NODE"), runtime.GOOS, runtime.GOARCH, sha256.Sum256(input))
    err = os.WriteFile(filepath.Join(os.Getenv("UNIC_POOL_OUT"), "receipt"), []byte(receipt), 0600)
    if err != nil { panic(err) }
    fmt.Fprintln(os.Stderr, "running")
    time.Sleep(8*time.Second)
}
GO
git add pool tools/dev/pool/worker.py main.go
./pool list --json > ../before.json
check_node() {
    node=$1
    platform=$2
    ./pool run --node "$node" --os "$platform" --tag go --out "../$platform" -- go run main.go >"../$platform.log" 2>&1 &
    owner=$!
    for _ in $(seq 1 600); do
        if grep -q '^running' "../$platform.log"; then break; fi
        kill -0 "$owner" 2>/dev/null || break
        sleep 0.2
    done
    grep -q '^running' "../$platform.log" || { wait "$owner"; return 1; }
    code=0
    ./pool run --node "$node" -- go version >"../$platform-busy.log" 2>&1 || code=$?
    wait "$owner"
    test "$code" = 75
    grep -q 'No matching idle host' "../$platform-busy.log"
    ./pool run --node "$node" -- go version > "../$platform-version"
    read -r actual target arch hash < "../$platform/receipt"
    test "$actual" = "$node"
    test "$target" = "$platform"
    test "$hash" = "$(shasum -a 256 main.go | cut -d' ' -f1)"
    grep -q "$platform/$arch" "../$platform-version"
    cat "../$platform/receipt"
}
check_node "$mac" darwin &
a=$!
check_node "$win" windows &
b=$!
failed=0
wait "$a" || failed=1
wait "$b" || failed=1
test "$failed" = 0
cd "$work"
shasum -a 256 src/main.go src/pool src/tools/dev/pool/worker.py before.json ./*/receipt ./*-busy.log ./*-version > SHA256SUMS
shasum -a 256 -c SHA256SUMS
