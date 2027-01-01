#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
bun scripts/prepare-demo.ts
./scripts/prepare-ui.sh "$PWD/build/demo"
cd build/demo
ohpm install --all
hvigorw --mode module -p product=default -p module=entry@default -p buildMode=debug assembleHap --no-daemon
