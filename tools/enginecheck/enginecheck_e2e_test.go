package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Failure inventory: a copied request slips through a cast, an inline literal
// or a build tag. An existing finding moves lines or hides a different one.
// A real transformation, a shared model or a review hint blocks the build.
// Tag variants double-report a finding. Reordering fields bypasses the check.
// The new checks mask an SDK identity change or an invalid import.
// A moved type changes shape, points at another owner, or hides later API drift.
// A root alias or constant survives removal, or its contract disappears too.
// The submission retirement hides a partial deletion, a different receiver,
// a changed signature, another removed method or a changed named type.
func TestEnginecheckE2E(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "enginecheck")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-mod=readonly", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build enginecheck: %v\n%s", err, out)
	}
	const imports = `package engine
import "github.com/uniclipboard/unic/engine/internal/devices"
`
	const sdk = imports + `type RequestID string
type PairCandidateRequest struct { RequestID RequestID; DeviceID string }
type PlainRequest struct { DeviceID string }
`
	const direct = `func PairCandidate(v PairCandidateRequest) {
	devices.Pair(devices.ID(v.RequestID), v.DeviceID)
}
`
	const service = "package devices\ntype ID string\n"
	const params = "func Pair(id ID, device string) {}\n"
	const duplicate = `type PairCandidateRequest struct { RequestID ID; DeviceID string }
func Pair(v PairCandidateRequest) { _ = v.DeviceID }
`
	const helper = `func PairCandidate(v PairCandidateRequest) { devices.Pair(toRequest(v)) }
func toRequest(v PairCandidateRequest) devices.PairCandidateRequest {
	return devices.PairCandidateRequest{RequestID: devices.ID(v.RequestID), DeviceID: v.DeviceID}
}
`
	tree := func(api, impl string) string {
		t.Helper()
		dir := t.TempDir()
		writeFixture(t, dir, "go.mod", "module github.com/uniclipboard/unic\n\ngo 1.23\n")
		writeFixture(t, dir, "engine/sdk.go", sdk+api)
		writeFixture(t, dir, "engine/internal/devices/service.go", service+impl)
		return dir
	}
	base := tree(direct, params)
	copied := tree(helper, duplicate)
	check := func(name, before, after string, fail bool, want ...string) {
		t.Helper()
		out, err := exec.Command(bin, before, after).CombinedOutput()
		t.Logf("%s: %v\n%s", name, err, out)
		var exit *exec.ExitError
		if (err != nil) != fail || err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			t.Errorf("%s: expected failure=%v", name, fail)
		}
		if strings.Count(string(out), "error: A03") > 1 {
			t.Errorf("%s: duplicate report across build tags", name)
		}
		for _, s := range want {
			if !strings.Contains(string(out), s) {
				t.Errorf("%s: missing %q", name, s)
			}
		}
	}
	check("copied request", base, copied, true, "A03", "devices.PairCandidateRequest", "engine.PairCandidateRequest", "service.go:3")
	check("existing request moved", copied, tree(helper, "\n"+duplicate), false, "existing: A03")
	check("direct parameters", copied, base, false)
	check("inline reordered fields", base, tree(`func PairCandidate(v PairCandidateRequest) {
		devices.Pair(devices.PairCandidateRequest{DeviceID: v.DeviceID, RequestID: devices.ID(v.RequestID)})
	}`, strings.Replace(duplicate, "RequestID ID; DeviceID string", "DeviceID string; RequestID ID", 1)), true, "error: A03")
	cast := tree(direct+"func call(v PlainRequest) { devices.Other(devices.Input(v)) }",
		params+"type Input struct { DeviceID string }\nfunc Other(v Input) {}\n")
	check("different request despite same count", copied, cast, true, "A03", "devices.Input")
	check("semantic mapping", base, tree(strings.Replace(helper, "v.DeviceID}", `"prefix"+v.DeviceID}`, 1), duplicate), false)
	check("method", base, tree(helper, duplicate+"func (*PairCandidateRequest) Valid() bool { return true }"), false, "A04")
	check("shared", base, tree(helper, duplicate+"func Retry(v PairCandidateRequest) {}"), false)
	check("retained whole value", base, tree(helper, strings.Replace(duplicate, "_ = v.DeviceID", "cache = v", 1)+"var cache any"), false)
	check("separate wire representation", base, tree(helper, strings.Replace(duplicate, "DeviceID string", "DeviceID string `json:\"id\"`", 1)), false)
	check("forwarding", base, tree(direct+`
func pass(id devices.ID, d string) { devices.Pair(id, d) }
`, params), false, "A05")
	check("collection copy", base, tree(direct+`
type batch struct { IDs []string }
func convertList(s []string) []string { return append([]string(nil), s...) }
func send(b batch) { devices.Send(devices.Batch{IDs: convertList(b.IDs)}) }
`, params+`
type Batch struct { IDs []string }
func Send(b Batch) { _ = make(map[string]bool, len(b.IDs)) }
`), false, "A06")

	tagged := tree(direct, params)
	writeFixture(t, tagged, "engine/tag.go", "//go:build unic_e2e\n\n"+imports+
		strings.NewReplacer("func PairCandidate(", "func tagged(", "devices.Pair(", "devices.Other(").Replace(helper))
	writeFixture(t, tagged, "engine/internal/devices/tag.go", "//go:build unic_e2e\n\npackage devices\n"+strings.Replace(duplicate, "func Pair(", "func Other(", 1))
	check("tag only", base, tagged, true, "error: A03", "tag.go:4", `(tags="unic_e2e")`)
	alias := tree(direct, params)
	writeFixture(t, alias, "engine/sdk.go", strings.Replace(sdk, "RequestID string", "RequestID = string", 1)+direct)
	check("API", base, alias, true, "RequestID")
	// A request owned by engine/api must still trigger A03 at the SDK boundary.
	apiRequest := func(body, service string) string {
		dir := tree(direct, params+service)
		writeFixture(t, dir, "engine/api/request.go", "package api\ntype LookupRequest struct { ID string }")
		writeFixture(t, dir, "engine/lookup.go", "package engine\nimport \"github.com/uniclipboard/unic/engine/api\"\nimport \"github.com/uniclipboard/unic/engine/internal/devices\"\nfunc Lookup(req api.LookupRequest) { devices.Lookup("+body+") }")
		return dir
	}
	check("shared contract request", apiRequest("req.ID", "func Lookup(id string) {}"),
		apiRequest("devices.Input(req)", "type Input struct { ID string }\nfunc Lookup(v Input) { _ = v.ID }"), true, "A03", "engine/api.LookupRequest")

	original := tree(direct+"type PluginID string\n", params)
	contract := func(target, body string) string {
		dir := tree(direct, params)
		writeFixture(t, dir, "engine/api/types.go", "package api\n"+body)
		if target != "" {
			writeFixture(t, dir, "engine/alias.go", "package engine\nimport \"github.com/uniclipboard/unic/engine/api\"\ntype PluginID = api."+target+"\n")
		}
		return dir
	}
	// Accept only the reviewed timestamp. Reject incorrect tags, loss of
	// the field on a later revision and simultaneous edits to older fields.
	const oldOrigin = "type HistoryOriginKind string"
	const handoffOrigin = oldOrigin + "; const OriginKindAppleHandoff HistoryOriginKind = \"apple_handoff\""
	originBefore := contract("", oldOrigin)
	check("handoff origin", originBefore, contract("", handoffOrigin), false)
	check("wrong handoff origin", originBefore, contract("", strings.Replace(handoffOrigin, "apple_handoff", "other", 1)), true, "OriginKindAppleHandoff")
	check("untyped handoff origin", originBefore, contract("", strings.Replace(handoffOrigin, " HistoryOriginKind =", " =", 1)), true, "OriginKindAppleHandoff")
	const oldObservation = "type Observation struct { CopyID string; LocalOnly bool }"
	const newObservation = "type Observation struct { CopyID string; AppleHandoff bool `json:\",omitempty\"`; LocalOnly bool }"
	observationBefore, observationAfter := contract("", oldObservation), contract("", newObservation)
	check("handoff observation", observationBefore, observationAfter, false)
	check("wrong handoff tag", observationBefore, contract("", strings.Replace(newObservation, ",omitempty", "remote", 1)), true, "Observation")
	check("changed local policy", observationBefore, contract("", strings.Replace(newObservation, "LocalOnly bool", "LocalOnly string", 1)), true, "Observation")
	check("removed handoff", observationAfter, observationBefore, true, "Observation")
	const oldHistory = "type HistoryItem struct { UpdatedAtMs int64; LastUsedAtMs int64 }"
	const newHistory = "type HistoryItem struct { UpdatedAtMs int64; LastSeenAtMs int64 `json:\"last_seen_at_ms\"`; LastUsedAtMs int64 }"
	historyBefore, historyAfter := contract("", oldHistory), contract("", newHistory)
	check("history occurrence", historyBefore, historyAfter, false)
	check("wrong occurrence tag", historyBefore, contract("", strings.Replace(newHistory, "last_seen_at_ms", "last_seen", 1)), true, "HistoryItem")
	check("changed history timestamp", historyBefore, contract("", strings.Replace(newHistory, "LastUsedAtMs int64", "LastUsedAtMs int", 1)), true, "HistoryItem")
	check("removed occurrence", historyAfter, historyBefore, true, "HistoryItem")
	// Derived clipboard fields are append-only. Changes to type, tag or
	// an existing field must still fail the complete shape comparison.
	const oldClipboard = "type ApplyTicket struct { Token string }; type HostCapabilities struct { Apply string }"
	const newClipboard = "type ApplyTicket struct { Token string; DerivePNG bool `json:\"derive_png,omitempty\"` }; type HostCapabilities struct { Apply string; DerivePNGFrom []string `json:\"derive_png_from,omitempty\"` }"
	clipboard := contract("", oldClipboard)
	check("derived clipboard", clipboard, contract("", newClipboard), false)
	check("clipboard tag drift", clipboard, contract("", strings.Replace(newClipboard, "derive_png,", "derived,", 1)), true, "ApplyTicket")
	check("clipboard source type drift", clipboard, contract("", strings.Replace(newClipboard, "[]string", "string", 1)), true, "HostCapabilities")
	check("clipboard existing field drift", clipboard, contract("", strings.Replace(newClipboard, "Token string", "Token int", 1)), true, "ApplyTicket")
	const oldApply = "type ApplyHistoryRequest struct { UserRestore bool; HistoryID string; ExpectedEpoch string; ExpectedSequence uint64 }"
	const newApply = "type ApplyHistoryRequest struct { UserRestore bool; HistoryID string; ExpectedEpoch string; ExpectedSequence uint64; AsImage bool `json:\"as_image,omitempty\"` }"
	applyBefore, applyAfter := contract("", oldApply), contract("", newApply)
	check("explicit image copy", applyBefore, applyAfter, false)
	check("image copy tag drift", applyBefore, contract("", strings.Replace(newApply, "as_image,", "image,", 1)), true, "ApplyHistoryRequest")
	check("image copy type drift", applyBefore, contract("", strings.Replace(newApply, "AsImage bool", "AsImage int", 1)), true, "ApplyHistoryRequest")
	check("image copy changed restore semantics", applyBefore, contract("", strings.Replace(newApply, "UserRestore bool", "Restore bool", 1)), true, "ApplyHistoryRequest")
	check("removed image copy", applyAfter, applyBefore, true, "ApplyHistoryRequest")
	moved := contract("", "type PluginID string")
	check("public contract", original, moved, false)
	legacy := contract("PluginID", "type PluginID string")
	check("remove root alias", legacy, moved, false)
	check("reject root alias", original, legacy, true, "PluginID")
	const backend = "type PluginID string\nconst BackendTailcat PluginID = \"builtin.tailcat\""
	withConstant := contract("PluginID", backend)
	writeFixture(t, withConstant, "engine/constant.go", "package engine\nimport \"github.com/uniclipboard/unic/engine/api\"\nconst BackendTailcat = api.BackendTailcat")
	check("remove forwarded constant", withConstant, contract("", backend), false)
	check("lost constant", withConstant, moved, true, "BackendTailcat")
	check("changed constant", withConstant, contract("", strings.Replace(backend, "builtin.tailcat", "different", 1)), true, "BackendTailcat")
	check("changed shape", original, contract("", "type PluginID int"), true, "PluginID")
	check("different owner type", moved, contract("Other", "type PluginID string; type Other string"), true, "PluginID")
	check("public package drift", moved, contract("", "type PluginID string; type Extra string"), true, "Extra")
	// apidiff alone ignores field tags. Test them after the initial move too.
	taggedInfo := func(tag string) string {
		return contract("", "type PluginID string\ntype SyncBackendInfo struct { ID PluginID `json:\""+tag+"\"` }")
	}
	check("contract JSON", taggedInfo("id"), taggedInfo("other"), true, "SyncBackendInfo")
	const request = "type SubmitRequest struct { RequestID string }\n"
	const submitMethod = `func (*Engine) SubmitContent(ctx context.Context, req api.SubmitRequest) (api.OperationID, error) { return "", nil }
`
	const submission = `import "context"
import "github.com/uniclipboard/unic/engine/api"
func inSubmitRequest(v api.SubmitRequest) string { return v.RequestID }
` + submitMethod
	const retained = `type Engine struct{}
type Other struct{}
func (*Other) SubmitContent() {}
func (*Engine) CommitContent() {}
`
	submitTree := func(api, methods string) string {
		dir := contract("", "type OperationID string\n"+api)
		writeFixture(t, dir, "engine/submit.go", "package engine\n"+methods)
		return dir
	}
	// A scoped approval must not hide extra fields, tag drift or signature changes.
	const priorDevice = "type ApproveDeviceRequest struct{ID string}\ntype Device struct{ID string}\n"
	const lanFields = "LANRequestID string `json:\"lan_request_id,omitempty\"`;LANRequestExpiresMS int64 `json:\"lan_request_expires_ms,omitempty\"`;LANRequestSent bool `json:\"lan_request_sent,omitempty\"`;"
	const lanDecision = "type LANDecision struct{RequestID string;Action string;Approval ApproveDeviceRequest}\n"
	const lanImports = `import "context"
import "github.com/uniclipboard/unic/engine/api"
func use(context.Context,api.Device){}
`
	const lanMethod = "func (*Engine) DecideLAN(context.Context,api.LANDecision)error{return nil}\n"
	lanBase := submitTree(priorDevice, lanImports+retained)
	lanNext := lanDecision + strings.Replace(priorDevice, "Device struct{", "Device struct{"+lanFields, 1)
	check("scoped LAN approval", lanBase, submitTree(lanNext, lanImports+retained+lanMethod), false)
	auto := strings.Replace(lanNext, "LANRequestSent", "LANRequestAutomatic bool `json:\"lan_request_automatic,omitempty\"`;LANRequestSent", 1)
	scoped := submitTree(lanNext, lanImports+retained+lanMethod)
	check("automatic review", scoped, submitTree(auto, lanImports+retained+lanMethod), false)
	restore := strings.Replace(auto, "LANRequestAutomatic", "LANRearmID string `json:\"lan_rearm_id,omitempty\"`; LANRequestRestore bool `json:\"lan_request_restore,omitempty\"`; LANRequestAutomatic", 1)
	check("restore review", scoped, submitTree(restore, lanImports+retained+lanMethod), false)
	check("restore tag drift", scoped, submitTree(strings.Replace(restore, "lan_rearm_id", "rearm", 1), lanImports+retained+lanMethod), true, "Device")
	check("automatic tag drift", scoped, submitTree(strings.Replace(auto, "lan_request_automatic", "automatic", 1), lanImports+retained+lanMethod), true, "Device")
	const hook = "func (*Engine) PairLANForE2E(context.Context,*Engine,bool)error{return nil}\n"
	check("no LAN test hook in production", lanBase, submitTree(lanNext, lanImports+retained+lanMethod+hook), true, "PairLANForE2E")
	lanTagged := submitTree(lanNext, lanImports+retained+lanMethod)
	writeFixture(t, lanTagged, "engine/lan_hooks_e2e.go", "//go:build unic_e2e\n\npackage engine\nimport \"context\"\n"+hook)
	check("scoped LAN test hook", lanBase, lanTagged, false)
	check("LAN tag drift", lanBase, submitTree(strings.Replace(lanNext, "lan_request_id", "other", 1), lanImports+retained+lanMethod), true, "Device")
	check("LAN extra decision field", lanBase, submitTree(strings.Replace(lanNext, "Action string", "Action string;Extra bool", 1), lanImports+retained+lanMethod), true, "LANDecision")
	check("LAN wrong parameter", lanBase, submitTree(lanNext, lanImports+retained+strings.Replace(lanMethod, "api.LANDecision", "bool", 1)), true, "DecideLAN")
	before := submitTree(request, submission+retained)
	after := submitTree("", retained)
	check("retire submission", before, after, false, `passed (tags="unic_e2e")`)
	check("method alone", before, submitTree(request, retained), true, "SubmitContent")
	check("request alone", before, submitTree("", "func (*Engine) SubmitContent() {}\n"+retained), true, "SubmitRequest")
	wrongSignature := submitTree(request, strings.Replace(submission, "api.OperationID", "string", 1)+retained)
	check("changed submission", before, wrongSignature, true, "SubmitContent")
	check("different baseline signature", wrongSignature, after, true, "SubmitRequest")
	check("other receiver", before, submitTree("", strings.Replace(retained, "func (*Other) SubmitContent() {}", "", 1)), true, "Other")
	check("lost commit", before, submitTree("", strings.Replace(retained, "func (*Engine) CommitContent() {}", "", 1)), true, "CommitContent")
	changedID := submitTree("", retained)
	writeFixture(t, changedID, "engine/api/types.go", "package api\ntype OperationID = string\n")
	check("changed ID during retirement", before, changedID, true, "OperationID")
	// Before the contract move the same request and result lived in engine.
	originalSubmit := tree(direct, params)
	writeFixture(t, originalSubmit, "engine/submit.go", "package engine\nimport \"context\"\n"+
		"type OperationID string\n"+request+retained+strings.ReplaceAll(submitMethod, "api.", ""))
	check("retire before contract move", originalSubmit, after, false)
	internalImport := contract("", "import _ \"github.com/uniclipboard/unic/engine/internal/devices\"\ntype PluginID string")
	check("contract dependency", moved, internalImport, true, "unexpected Engine dependency")
	// A second move must keep the first contract intact and preserve methods.
	first := contract("", "type PluginID string")
	writeFixture(t, first, "engine/device.go", "package engine\nimport \"github.com/uniclipboard/unic/engine/api\"\ntype Device struct{ID api.PluginID}\nfunc (Device) DisplayName() string {return \"\"}")
	second := func(method string) string {
		return contract("", "type PluginID string\ntype Device struct{ID PluginID}\n"+method)
	}
	check("device move", first, second("func (Device) DisplayName() string {return \"\"}"), false)
	check("lost method", first, second(""), true, "Device")
	check("changed receiver", first, second("func (*Device) DisplayName() string {return \"\"}"), true, "Device")
	dep := tree(direct, params)
	writeFixture(t, dep, "engine/internal/history/types.go", "package history\n")
	writeFixture(t, dep, "engine/internal/devices/bad.go", "package devices\nimport _ \"github.com/uniclipboard/unic/engine/internal/history\"\n")
	check("dependency", base, dep, true, "unexpected Engine dependency")
}

func writeFixture(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
