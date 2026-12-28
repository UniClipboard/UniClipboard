# Go has no default output directory for `go build`; this puts binaries in dist/.
.PHONY: build test clean docs-check
build:
	go build -o dist/ ./app/service/cmd/... ./app/desktop/cmd/boardui-demo ./app/desktop/cmd/unic-desktop-demo ./plugins/examples/...
	go run ./app/desktop/build -out dist

# Build and run Desktop with a persistent, isolated development profile.
# Logs stay in the terminal and Ctrl-C stops the whole session (tray, GUI,
# Quick Panel and the unicd generation the tray owns).
.PHONY: run-desktop run-desktop-demo run-ios
run-desktop:
ifeq ($(OS),Windows_NT)
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools/dev/run-desktop.ps1
else
	go build -o dist/ ./app/service/cmd/unic ./app/service/cmd/unicd
	go run ./app/desktop/build -out dist
	@bash tools/dev/run-desktop.sh
endif

# Native Desktop with an in-memory demo service. Try DEVICES=10 or DEVICES=20.
run-desktop-demo: DEVICES ?= 5
run-desktop-demo: SEED ?= app/desktop/internal/desktopdemo/testdata/devices-$(DEVICES).json
run-desktop-demo:
	go run ./app/desktop/cmd/unic-desktop-demo --page devices --theme light --seed "$(SEED)" \
		$(if $(filter 20,$(DEVICES)),--width 1360 --height 860,--width 1176 --height 752) $(ARGS)

.PHONY: trigger-cue
trigger-cue:
	@bash tools/dev/trigger-cue.sh "$${CUE}"

# Boot an iOS Simulator, build the current Go XCFramework + Expo iOS app,
# install the freshly built .app onto the simulator, and launch it.
run-ios:
	@bash tools/dev/run-ios.sh

test:
	go test -race ./...
clean:
	rm -rf dist

# Documentation lifecycle checks (links, archive references, architecture front matter, staleness).
docs-check:
	go run ./tools/docscheck

.PHONY: build-headless package-headless package-desktop headless-e2e relay-upgrade-e2e
build-headless:
	go build -o dist/ ./app/service/cmd/unic ./app/service/cmd/unicd
package-headless:
	go run ./tools/package
package-desktop:
	go run ./tools/package -desktop
headless-e2e:
	UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS=$(CURDIR)/.cache/0015-acceptance go test -race ./e2e/headless -v -count=1

RELAY_UPGRADE_ARTIFACTS ?= $(CURDIR)/.cache/relay-upgrade
relay-upgrade-e2e:
	mkdir -p "$(RELAY_UPGRADE_ARTIFACTS)"
	go test -race ./internal/store ./engine -run '^(TestReleasedSchemaSteps|TestRelayProfileUpgradeE2E)$$' -count=1 -v -artifacts -outputdir "$(RELAY_UPGRADE_ARTIFACTS)"

.PHONY: real-e2e real-e2e-doctor
REAL_SUITE ?= sync
real-e2e:
	go run ./e2e/real run --lab "$(LAB)" --suite "$(REAL_SUITE)"
real-e2e-doctor:
	go run ./e2e/real doctor --lab "$(LAB)" --suite "$(REAL_SUITE)"

# Nonvisual local TLS acceptance, including production release assembly.
.PHONY: posthog-e2e
posthog-e2e:
	mkdir -p .cache/0019/bin
	go build -race -tags unic_e2e -o .cache/0019/bin/unicd ./app/service/cmd/unicd
	go build -race -o .cache/0019/bin/unic ./app/service/cmd/unic
	TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_BIN=$(CURDIR)/.cache/0019/bin UNIC_E2E_ARTIFACTS=$(CURDIR)/.cache/0019/acceptance go test -race ./e2e/cli -run '^TestPostHog' -count=1 -v

# A PASS line can precede a nonzero Go exit. Preserve both Go and tee failures.
# macOS ships GNU Make 3.81, which predates .SHELLFLAGS.
sync-observability-e2e sync-path-e2e logs-export-e2e service-lifecycle-e2e \
service-lifecycle-bench web-interop-e2e transfer-e2e: SHELL := /bin/bash -o pipefail

.PHONY: sync-observability-e2e
sync-observability-e2e:
	mkdir -p .cache/0020/bin
	go build -race -tags unic_e2e -o .cache/0020/bin/unicd ./app/service/cmd/unicd
	go build -race -o .cache/0020/bin/unic ./app/service/cmd/unic
	TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_BIN=$(CURDIR)/.cache/0020/bin UNIC_E2E_ARTIFACTS=$(CURDIR)/.cache/0020/acceptance go test -race ./e2e/cli -run '^Test(SyncObservability(Faults)?|SyncConnectionLogs)$$' -count=1 -v | tee .cache/0020/acceptance.run.log
	rg -q '^--- PASS: TestSyncObservability ' .cache/0020/acceptance.run.log
	rg -q '^--- PASS: TestSyncObservabilityFaults ' .cache/0020/acceptance.run.log
	rg -q '^--- PASS: TestSyncConnectionLogs ' .cache/0020/acceptance.run.log

.PHONY: sync-path-e2e
sync-path-e2e:
	mkdir -p .cache/0020/real-bin
	go build -race -tags ts_omit_captiveportal,ts_omit_portmapper -o .cache/0020/real-bin/unicd ./app/service/cmd/unicd
	UNIC_SYNC_PATH_E2E=1 UNIC_SYNC_PATH_BIN=$(CURDIR)/.cache/0020/real-bin UNIC_SYNC_PATH_ARTIFACTS=$(CURDIR)/.cache/0020/real-path go test -race ./e2e/syncpath -run '^TestPassivePaths$$' -count=1 -v | tee .cache/0020/real-path.run.log
	rg -q '^--- PASS: TestPassivePaths ' .cache/0020/real-path.run.log
	rg -q '^ +--- PASS: TestPassivePaths/direct ' .cache/0020/real-path.run.log
	rg -q '^ +--- PASS: TestPassivePaths/derp ' .cache/0020/real-path.run.log
	UNIC_SYNC_PATH_E2E=1 IN_TS_TEST=true TS_DEBUG_NEVER_DIRECT_UDP=true go test -race ./e2e/syncpath -run '^TestTailcat(ReconnectAfterListenerRestart|SameRelayPeerIsolation)$$' -count=1 -v | tee .cache/0020/reconnect.run.log
	rg -q '^--- PASS: TestTailcatReconnectAfterListenerRestart ' .cache/0020/reconnect.run.log
	rg -q '^--- PASS: TestTailcatSameRelayPeerIsolation ' .cache/0020/reconnect.run.log

.PHONY: logs-export-e2e
logs-export-e2e:
	mkdir -p .cache/logs-export/bin
	go build -race -o .cache/logs-export/bin/unic ./app/service/cmd/unic
	TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_BIN=$(CURDIR)/.cache/logs-export/bin UNIC_E2E_ARTIFACTS=$(CURDIR)/.cache/logs-export/acceptance go test -race ./e2e/cli -run '^TestLogsExport$$' -count=1 -v | tee .cache/logs-export/run.log
	rg -q '^--- PASS: TestLogsExport ' .cache/logs-export/run.log

# Real-process acceptance for on-demand CLI service lifecycle (0021). Fixture controls are build-tagged.
.PHONY: service-lifecycle-e2e
service-lifecycle-e2e:
	mkdir -p .cache/0021/bin
	go build -race -tags unic_e2e -o .cache/0021/bin/unicd ./app/service/cmd/unicd
	go build -race -tags unic_e2e -o .cache/0021/bin/unic ./app/service/cmd/unic
	TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_BIN=$(CURDIR)/.cache/0021/bin UNIC_E2E_ARTIFACTS=$(CURDIR)/.cache/0021/acceptance go test -race ./e2e/cli -run '^TestServiceLifecycle$$' -count=1 -v | tee .cache/0021/run.log
	rg -q '^--- PASS: TestServiceLifecycle ' .cache/0021/run.log

# Cost and residue comparison. BASELINE_SRC is a clean checkout of the baseline commit (git worktree add --detach DIR COMMIT).
.PHONY: service-lifecycle-bench
service-lifecycle-bench:
	test -n "$(BASELINE_SRC)"
	mkdir -p .cache/0021/bench/base .cache/0021/bench/cand
	cd $(BASELINE_SRC) && go build -o $(CURDIR)/.cache/0021/bench/base/ ./app/service/cmd/unic ./app/service/cmd/unicd
	go build -o .cache/0021/bench/cand/ ./app/service/cmd/unic ./app/service/cmd/unicd
	TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_BIN=$(CURDIR)/.cache/0021/bin UNIC_BENCH_BASE=$(CURDIR)/.cache/0021/bench/base UNIC_BENCH_CAND=$(CURDIR)/.cache/0021/bench/cand UNIC_E2E_ARTIFACTS=$(CURDIR)/.cache/0021/acceptance go test ./e2e/cli -run '^TestServiceLifecycleResources$$' -count=1 -v | tee .cache/0021/bench.log
	rg -q '^--- PASS: TestServiceLifecycleResources ' .cache/0021/bench.log

# Temporary transfer (0022) against the real browser transfer page code. Needs bun and the
# uc-website checkout (UC_WEBSITE). The page runs the pinned tailcat wasm build under bun.
.PHONY: web-interop-e2e
web-interop-e2e:
	test -n "$(UC_WEBSITE)"
	mkdir -p .cache/0022
	TMPDIR=/private/tmp UNIC_WEB_INTEROP=1 UC_WEBSITE=$(UC_WEBSITE) UNIC_E2E_ARTIFACTS=$(CURDIR)/.cache/0022/acceptance go test ./e2e/webinterop -run '^TestBrowserInterop$$' -count=1 -v | tee .cache/0022/web-interop.run.log
	rg -q '^--- PASS: TestBrowserInterop ' .cache/0022/web-interop.run.log
	rg -q '^ +--- PASS: TestBrowserInterop/page-to-unic ' .cache/0022/web-interop.run.log
	rg -q '^ +--- PASS: TestBrowserInterop/unic-to-page ' .cache/0022/web-interop.run.log

# Process-level acceptance of the user-intent CLI and temporary transfer (0022), unic against unic.
.PHONY: transfer-e2e
transfer-e2e:
	mkdir -p .cache/0022
	TMPDIR=/private/tmp UNIC_E2E=1 go test ./e2e/cli -run '^TestCLI$$/^(temporary-transfer|transfer-code|send-to-device)$$' -count=1 -v | tee .cache/0022/transfer.run.log
	rg -q '^--- PASS: TestCLI ' .cache/0022/transfer.run.log
	rg -q '^ +--- PASS: TestCLI/temporary-transfer ' .cache/0022/transfer.run.log
	rg -q '^ +--- PASS: TestCLI/transfer-code ' .cache/0022/transfer.run.log
	rg -q '^ +--- PASS: TestCLI/send-to-device ' .cache/0022/transfer.run.log

# Canonical Desktop acceptance: catalogue, real processes, native window evidence.
.PHONY: desktop-e2e desktop-e2e-list desktop-e2e-doctor desktop-designspec-full desktop-cue-gate desktop-cue-shots
desktop-e2e:
	python3 app/desktop/e2e/run.py run $(if $(SUITE),--suite "$(SUITE)") $(if $(INCLUDE_CASES),--include-cases "$(INCLUDE_CASES)") $(if $(CASE),--case "$(CASE)") $(if $(SHARD),--shard "$(SHARD)") $(if $(GUEST),--guest "$(GUEST)") $(if $(CONTROL),--control-dir "$(CONTROL)")
desktop-e2e-list:
	python3 app/desktop/e2e/run.py list $(if $(SUITE),--suite "$(SUITE)") $(if $(INCLUDE_CASES),--include-cases "$(INCLUDE_CASES)") $(if $(SHARD),--shard "$(SHARD)")
desktop-e2e-doctor:
	python3 app/desktop/e2e/run.py doctor $(if $(SUITE),--suite "$(SUITE)") $(if $(CASE),--case "$(CASE)")
desktop-designspec-full:
	UNIC_DESIGNSPEC_FULL=1 TMPDIR=/private/tmp go test -race -count=1 -run '^TestDesignSpec' ./app/desktop/internal/desktopui ./app/desktop/internal/desktopui/panel ./app/desktop/internal/desktopui/designspec
desktop-cue-gate:
	UNIC_DESIGNSPEC_FULL=1 TMPDIR=/private/tmp go test -race -count=1 -v -run '^TestDesignSpecCue' ./app/desktop/internal/desktopui
desktop-cue-shots:
	UNIC_DESIGNSPEC_FULL=1 UNIC_DESIGNSPEC_SHOT_DIR=$(CURDIR)/.cache/cue-shots TMPDIR=/private/tmp go test -count=1 -run '^TestDesignSpecCueAlignment$$' ./app/desktop/internal/desktopui

# Production trace processes, private local TLS receiver, no GUI or clipboard.
.PHONY: traces-e2e
traces-e2e:
	sh docs/exec/evidence/observability-traces/replay.sh

# List workloads by default. Example: make bench ARGS="plan desktop --json"
.PHONY: bench bench-win-vm
bench:
	@./bench $(or $(ARGS),list)

# Parallels guest configuration.
BENCH_SUITE ?= all
BENCH_TRACK ?= both
BENCH_DATASET ?= empty,standard
BENCH_PROFILE ?= default
BENCH_REPS ?= 3
VM ?= Windows 11
BENCH_ARCH ?= arm64

bench-win-vm:
	python3 tools/bench/vm/run_parallels.py \
		--vm "$(VM)" \
		--arch "$(BENCH_ARCH)" \
		--suite "$(BENCH_SUITE)" \
		--track "$(BENCH_TRACK)" \
		$(if $(BENCH_DATASET),--dataset "$(BENCH_DATASET)") \
		--profile "$(BENCH_PROFILE)" \
		--repetitions "$(BENCH_REPS)" \
		--output "$(or $(BENCH_OUT),.build/bench/win-$(BENCH_ARCH))"

# Compare the working tree to the start of the Engine rewrite, or BASE.
BASE ?= a6fd2cfac118dd70a95a3b21477d7ff8111d1dc3
.PHONY: arch-check
arch-check:
	@set -eu; \
	base=$$(git rev-parse --verify --end-of-options "$(BASE)^{commit}"); \
	tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	echo "Comparing $$base with the working tree"; \
	git archive -o "$$tmp/base.tar" "$$base" -- go.mod go.sum engine internal plugin plugins sourceapp; \
	tar -xf "$$tmp/base.tar" -C "$$tmp"; \
	go -C tools/enginecheck run -mod=readonly . "$$tmp" "$(CURDIR)"
