package main

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"log"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/packages"
)

const contractPath = root + "/api"
const directoryPath = contractPath + "/directory"
const oldDirectoryPath = rootPrefix + "internal/directory"
const oldProcessPath = rootPrefix + "internal/pluginproc"
const oldAuditPath = rootPrefix + "internal/audit"

// Project approved moves onto the baseline SDK before comparing all users.
// A type already in api never qualifies for another move.
func checkSDK(old *packages.Package, current, previous, contract *types.Package) {
	if contract == nil {
		if previous != nil {
			log.Fatal("missing engine/api")
		}
		checkCompatibility(old.Types, current)
		return
	}

	names := []string{"PluginID", "TransportKind", "SyncTargetKind", "BackendDisposition", "SyncBackendInfo",
		"TransferPart", "TransferOffer", "TransferRepresentation", "TransferFile", "TransferContent",
		"Device", "DeviceBinding", "DeviceInfo", "DeviceKind", "DeviceOS", "Connection", "SyncDirection",
		"BindingSyncPolicy", "SyncCompatibility", "SyncCompatibilityStatus", "Candidate", "Introducer",
		"Channel", "Peer", "BindingRequest", "ApproveDeviceRequest", "AddChannelRequest", "PairingCode",
		"PairingCodeState", "SensitiveTicket",
		"AuditBackgroundPerfProcess", "AuditBackgroundPerfWindow", "AuditBackgroundPerfResult",
		"DeviceID", "OperationID", "RequestID", "HistoryID", "ItemID",
		"ReceiptID", "ContentID", "PartID", "LeaseID", "Lifecycle",
		"RuntimeState", "Ability", "HostCapabilities", "Capabilities", "EventKind",
		"ObjectRef", "Limits", "HistoryCleanupSettings", "DirectorySyncSettings", "RelaySyncSettings",
		"LanDirectSettings", "SyncSettings", "BackendSyncPolicy", "FileCacheSettings", "StorageSettings",
		"ResourcePolicy", "HistoryOptions", "Code", "OperationKind", "Phase",
		"PairingResult", "TargetState", "ReceiptStage", "TransportRoute", "TransferProgress",
		"Outcome", "ReceiveState", "ReceiveProgress", "ReceiveOperation", "Origin",
		"SubmissionPhase", "SyncDisposition", "WritebackGuard", "ApplyKind", "DeliveryMode",
		"CommitRequest", "SendHistoryRequest", "ActionExportFile", "ActionEffect", "CueAction",
		"CueMatch", "CueMatchInput", "RunActionRequest", "ObserveMode", "Observation",
		"Disposition", "ObservationResult", "ApplyToken", "ApplyRequest", "ApplyTicket",
		"ActiveApply", "ApplyState", "ApplyResult", "ApplyOutcome", "RestoreSyncResult", "PartKind",
		"PartDescriptor", "ContentDescriptor", "ContentHandle", "FileMeta", "ReceivedFile",
		"RepresentationInput", "FolderEntry", "FileCacheState", "CacheFileState", "ReceivedContent",
		"HistoryAnnotationAsset", "HistoryAnnotation", "HistoryKind", "HistoryOriginKind", "HistorySearchSort",
		"HistorySearchType", "HistoryTagMatch", "HistoryFilter", "HistorySearchSource", "HistorySearchQuery",
		"HistoryOrigin", "HistoryPartSummary", "HistoryBackendSyncState", "HistoryTargetSyncState", "HistoryItem",
		"HistoryImportResult", "HistorySearchRange", "HistorySearchPreview", "HistorySearchCandidatesRequest", "HistorySearchCounts",
		"HistorySyncState", "DiagnosticStage", "DiagnosticResult", "DiagnosticBackend", "DiagnosticContentKind",
		"DiagnosticRecord", "ProductEvent", "TraceSpanKind", "TraceSpanSpec", "TraceSpanFinish",
		"AuditOptions", "ActionInfo", "LuaPluginSpec", "PluginInstance", "PluginProcess",
		"AuditBackgroundPerfQuery",
		"CaptureBlockReport", "AuditPluginPerfQuery", "AuditPluginPerfSeries", "AuditPluginPerfResult",
		"AuditGapWindow", "AuditAvailability", "AuditListQuery", "AuditListResult",
		"AuditStageSummary", "AuditTraceSummary", "AuditTarget", "AuditAttempt",
		"DirectoryListing", "FolderLister", "LANDirectDestination",
		"Tracer", "RelayAuthProvider", "OfficialRelayAuthProvider",
		"ReceivedDirectory", "AuditStepMeta", "AuditStep", "AuditTraceDetail",
		"DirectorySource", "LANDirectorySource", "DirectoryEntry", "StoredDirectory",
		"FileSource", "PersistentFileSource", "FileInput", "ContentInput",
		"SubmitRequest", "AutomaticTextRequest",
		"InstanceID", "Self", "Event",
		"DeleteItemRequest",
		"HistorySearchCountsRequest", "ListHistoryRequest", "HistoryPage", "UpdateItemRequest",
		"HistorySearchHit", "HistorySearchPage", "HistorySearchCandidate", "HistorySearchCandidatesPage",
		"HistoryEnrichRequest", "ApplyHistoryRequest", "HistoryImportRequest", "HistorySearchRequest",
		"JoinRequest", "JoinTicketRequest",
		"SetBindingSyncRequest", "SetBindingPolicyRequest", "UpdateBindingRequest", "UnpairDeviceRequest",
		"RemoveChannelRequest", "PairChannelRequest", "RenameDeviceRequest", "TrustDeviceRequest",
		"PairCandidateRequest", "RenameChannelRequest", "SetChannelEnabledRequest", "SetChannelAutoApplyRequest",
	}
	moved := map[types.Object]bool{}
	for _, name := range names {
		before, ok := old.Types.Scope().Lookup(name).(*types.TypeName)
		after := contract.Scope().Lookup(name)
		if !ok || before.IsAlias() || after == nil || previous != nil && previous.Scope().Lookup(name) != nil {
			continue
		}
		checkDataType(before, after)
		moved[before] = true
	}
	removed := retiredExports(old.Types, current, previous, contract, moved)
	checkFormerAliases(old, previous, contract, removed, moved)
	retireSubmission(old.Types, current, previous, contract, removed)
	checkContractMove(old.Types, previous, contract, moved, removed)
	baseline := old.Types
	if len(removed) != 0 {
		baseline = relocatedSDK(old, contract, moved, removed)
	}
	if device := contract.Scope().Lookup("Device"); device != nil {
		projectResult(baseline, current, "ReconnectDevice", device.Type(), types.Typ[types.String], types.Typ[types.Int64])
	}
	projectControl(baseline, current, "SetAuditEnabled", types.Typ[types.Bool])
	if decision := contract.Scope().Lookup("LANDecision"); decision != nil {
		projectControl(baseline, current, "DecideLAN", decision.Type())
	}
	request, state := contract.Scope().Lookup("NearbyRequest"), contract.Scope().Lookup("NearbyState")
	if request != nil && state != nil {
		projectResult(baseline, current, "Nearby", state.Type(), request.Type())
	}
	if command, result := contract.Scope().Lookup("ManagementCommand"), contract.Scope().Lookup("ManagementSnapshot"); command != nil && result != nil {
		projectResult(baseline, current, "ManagePlugin", result.Type(), command.Type())
	}
	checkCompatibility(baseline, current)
}

// Project the exact approved Engine control signature on its first
// addition. Existing signatures, removals and all other additions still go through apidiff.
func projectControl(old, current *types.Package, name string, arguments ...types.Type) {
	projectResult(old, current, name, nil, arguments...)
}

func projectResult(old, current *types.Package, name string, result types.Type, arguments ...types.Type) {
	before, after := old.Scope().Lookup("Engine"), current.Scope().Lookup("Engine")
	if before == nil || after == nil {
		return
	}
	engine, ok := before.Type().(*types.Named)
	if !ok {
		return
	}
	if prior, _, _ := types.LookupFieldOrMethod(engine, true, old, name); prior != nil {
		return
	}
	method, _, _ := types.LookupFieldOrMethod(after.Type(), true, current, name)
	if method == nil {
		return
	}
	ctx := importedPackage(old, "context")
	if ctx == nil {
		return
	}
	param := func(t types.Type) *types.Var { return types.NewVar(token.NoPos, old, "", t) }
	params := []*types.Var{param(ctx.Scope().Lookup("Context").Type())}
	for _, arg := range arguments {
		params = append(params, param(arg))
	}
	var results []*types.Var
	if result != nil {
		results = append(results, param(result))
	}
	results = append(results, param(types.Universe.Lookup("error").Type()))
	sig := types.NewSignatureType(param(types.NewPointer(engine)), nil, nil,
		types.NewTuple(params...),
		types.NewTuple(results...), false)
	engine.AddMethod(types.NewFunc(token.NoPos, old, name, sig))
}

// Decision 0068 retires the method and its request together. Before the
// contract move both parameter and result types belonged to the SDK root.
func retireSubmission(old, current, previous, contract *types.Package, removed map[types.Object]bool) {
	if contract.Scope().Lookup("SubmitRequest") != nil || current.Scope().Lookup("SubmitRequest") != nil {
		return
	}
	owner := previous
	if owner == nil {
		owner = old
	}
	req, ok := owner.Scope().Lookup("SubmitRequest").(*types.TypeName)
	if !ok || req.IsAlias() {
		return
	}
	method := func(pkg *types.Package) types.Object {
		if engine, ok := pkg.Scope().Lookup("Engine").(*types.TypeName); ok {
			obj, _, _ := types.LookupFieldOrMethod(engine.Type(), true, pkg, "SubmitContent")
			return obj
		}
		return nil
	}
	fn, ok := method(old).(*types.Func)
	if !ok || method(current) != nil {
		return
	}
	sig := fn.Signature()
	if sig.Recv().Type().String() != "*"+root+".Engine" ||
		sig.Params().Len() != 2 || sig.Params().At(0).Type().String() != "context.Context" ||
		sig.Params().At(1).Type() != req.Type() || sig.Results().Len() != 2 ||
		sig.Results().At(0).Type().String() != owner.Path()+".OperationID" ||
		sig.Results().At(1).Type() != types.Universe.Lookup("error").Type() {
		return
	}
	removed[fn] = true
	removed[req] = true
}

func importedPackage(pkg *types.Package, path string) *types.Package {
	if pkg != nil {
		for _, dep := range pkg.Imports() {
			if dep.Path() == path {
				return dep
			}
		}
	}
	return nil
}

// Check the actual owner of each former alias. The manifest package moves
// intact, including Validate. Audit values move without private sanitizers.
func checkFormerAliases(old *packages.Package, previous, contract *types.Package, removed, moved map[types.Object]bool) {
	prior := importedPackage(previous, directoryPath)
	if pkg := old.Imports[oldDirectoryPath]; pkg != nil {
		prior = pkg.Types
	}
	if prior != nil {
		directory := importedPackage(contract, directoryPath)
		if directory == nil {
			log.Fatal("missing directory contract")
		}
		checkCompatibility(prior, directory)
	}
	for name, origin := range map[string]string{
		"SourceApplication":      rootPrefix + "sourceapp.Application",
		"DirectoryManifest":      oldDirectoryPath + ".Manifest",
		"DirectoryRoot":          oldDirectoryPath + ".Root",
		"DirectoryManifestEntry": oldDirectoryPath + ".Entry",
		"AuditReceivePath":       oldAuditPath + ".ReceivePath",
		"AuditReceiveTransfer":   oldAuditPath + ".ReceiveTransfer",
	} {
		obj, ok := old.Types.Scope().Lookup(name).(*types.TypeName)
		if !ok || !obj.IsAlias() {
			continue
		}
		n, ok := types.Unalias(obj.Type()).(*types.Named)
		if !ok || n.Obj().Pkg().Path()+"."+n.Obj().Name() != origin {
			log.Fatalf("unexpected alias owner: %s", name)
		}
		if n.Obj().Pkg().Path() == oldAuditPath {
			checkDataType(n.Obj(), contract.Scope().Lookup(name))
			moved[obj] = true
		}
		removed[obj] = true
	}
}

// Only the approved moves and their earlier root re-exports may disappear.
// checkContractMove checks the destination before the SDK comparison.
func retiredExports(old, current, previous, contract *types.Package, moved map[types.Object]bool) map[types.Object]bool {
	removed := make(map[types.Object]bool)
	for _, name := range contract.Scope().Names() {
		if !token.IsExported(name) || name == "Settings" {
			continue
		}
		if current.Scope().Lookup(name) != nil {
			log.Fatalf("public contract must be used directly from engine/api: %s", name)
		}
		obj := old.Scope().Lookup(name)
		if obj == nil {
			continue
		}
		if moved[obj] || movedConstant(obj, moved) || wasForwarded(obj, previous) {
			removed[obj] = true
		}
	}
	return removed
}

func wasForwarded(obj types.Object, previous *types.Package) bool {
	if previous == nil {
		return false
	}
	target := previous.Scope().Lookup(obj.Name())
	if target == nil || !types.Identical(obj.Type(), target.Type()) {
		return false
	}
	switch v := obj.(type) {
	case *types.TypeName:
		return v.IsAlias()
	case *types.Const:
		c, ok := target.(*types.Const)
		return ok && constant.Compare(v.Val(), token.EQL, c.Val())
	}
	return false
}

func relocatedSDK(old *packages.Package, contract *types.Package, moved, removed map[types.Object]bool) *types.Package {
	// Keep references in baseline signatures resolvable while removing the
	// retired names from its exported surface. Never rename fields or locals.
	for id, obj := range old.TypesInfo.Defs {
		if removed[obj] {
			id.Name = "_retired" + obj.Name()
		}
	}
	for id, obj := range old.TypesInfo.Uses {
		if removed[obj] && obj.Pkg() == old.Types {
			id.Name = "_retired" + obj.Name()
		}
	}
	imports := packageImports{}
	for path, pkg := range old.Imports {
		imports[path] = pkg.Types
	}
	// Without a move, private baseline helpers may still use api.SubmitRequest.
	if len(moved) != 0 {
		imports[contractPath] = contract
	}
	for _, file := range old.Syntax {
		// The method set was checked before replacing the receiver by an alias.
		file.Decls = slices.DeleteFunc(file.Decls, func(decl ast.Decl) bool {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil {
				return false
			}
			t := old.TypesInfo.Defs[fn.Name].(*types.Func).Signature().Recv().Type()
			if ptr, ok := t.(*types.Pointer); ok {
				t = ptr.Elem()
			}
			n, ok := t.(*types.Named)
			return ok && moved[n.Obj()]
		})
		changed := false
		for node := range ast.Preorder(file) {
			ts, ok := node.(*ast.TypeSpec)
			if !ok || !moved[old.TypesInfo.Defs[ts.Name]] {
				continue
			}
			ts.Assign = ts.Name.End()
			ts.Type = &ast.SelectorExpr{X: ast.NewIdent("contractAPI"), Sel: ast.NewIdent(old.TypesInfo.Defs[ts.Name].Name())}
			changed = true
		}
		if changed {
			astutil.AddNamedImport(old.Fset, file, "contractAPI", contractPath)
		}
	}
	cfg := types.Config{Importer: imports, IgnoreFuncBodies: true, DisableUnusedImportCheck: true}
	pkg, err := cfg.Check(root, old.Fset, old.Syntax, nil)
	if err != nil {
		log.Fatal(err)
	}
	return pkg
}

// The data package exposes only types and constants. During a move, check
// both the original exports and the additions against their previous owners.
func checkContractMove(sdk, previous, current *types.Package, moved, removed map[types.Object]bool) {
	if previous != nil {
		for _, name := range previous.Scope().Names() {
			if token.IsExported(name) && current.Scope().Lookup(name) == nil && !removed[previous.Scope().Lookup(name)] {
				log.Fatalf("missing public contract: %s", name)
			}
		}
	}
	for _, name := range current.Scope().Names() {
		if !token.IsExported(name) {
			continue
		}
		var before types.Object
		if previous != nil {
			before = previous.Scope().Lookup(name)
		}
		after := current.Scope().Lookup(name)
		if before == nil {
			before = checkAddedContract(sdk, after, moved)
			if before == nil {
				continue
			}
		} else if _, ok := before.(*types.TypeName); ok {
			checkDataType(before, after)
			continue
		}
		a, aok := before.(*types.Const)
		b, bok := after.(*types.Const)
		if !aok || !bok || types.TypeString(a.Type(), ownerQualifier) != types.TypeString(b.Type(), ownerQualifier) || !constant.Compare(a.Val(), token.EQL, b.Val()) {
			log.Fatalf("unexpected public contract: %s", name)
		}
	}
}

// Return the previous constant for value comparison. Type moves are checked here.
func checkAddedContract(sdk *types.Package, after types.Object, moved map[types.Object]bool) types.Object {
	name := after.Name()
	before := sdk.Scope().Lookup(name)
	if moved[before] {
		return nil
	}
	if name == "OriginKindAppleHandoff" && before == nil {
		c, ok := after.(*types.Const)
		if !ok || types.TypeString(c.Type(), ownerQualifier) != "HistoryOriginKind" || c.Val().Kind() != constant.String || constant.StringVal(c.Val()) != "apple_handoff" {
			log.Fatal("unexpected public contract: OriginKindAppleHandoff")
		}
		return nil
	}
	if name == "LANInstance" && before == nil {
		c, ok := after.(*types.Const)
		if !ok || c.Type() != types.Typ[types.UntypedString] || constant.StringVal(c.Val()) != "engine:lan" {
			log.Fatal("unexpected public contract: LANInstance")
		}
		return nil
	}
	// Only the approved declarations may be added. Existing declarations
	// continue to use the baseline compatibility checks.
	shapes := map[string]string{
		"ManagementCommand":  `struct{Instance PluginID "json:\"instance\"";Authorization string "json:\"authorization\"";Subject string "json:\"subject,omitempty\"";Profile string "json:\"profile\"";embedded ManagementRequest github.com/uniclipboard/unic/plugin.ManagementRequest ""}`,
		"ManagementSnapshot": `struct{Run string "json:\"run,omitempty\"";Subject string "json:\"subject,omitempty\"";Revision uint64 "json:\"revision,omitempty\"";Expires int64 "json:\"expires,omitempty\"";Definitions []github.com/uniclipboard/unic/plugin.ManagementOperation "json:\"definitions,omitempty\"";embedded ManagementResult github.com/uniclipboard/unic/plugin.ManagementResult ""}`,
		"LANDecision":        `struct{RequestID string "";Action string "";Approval ApproveDeviceRequest ""}`,
		"NearbyRequest":      `struct{Action string "json:\"action\"";Window string "json:\"window,omitempty\"";Handle string "json:\"handle,omitempty\""}`,
		"NearbyPeer":         `struct{Handle string "json:\"handle\"";Instance string "json:\"instance\"";Label string "json:\"label\""}`,
		"NearbyState":        `struct{Window string "json:\"window\"";Label string "json:\"label\"";ExpiresAtMS int64 "json:\"expires_at_ms\"";Status string "json:\"status\"";Peers []NearbyPeer "json:\"peers\"";PeerID string "json:\"peer_id,omitempty\""}`,
	}
	if shape, known := shapes[name]; known && before == nil {
		t, ok := after.(*types.TypeName)
		if !ok || t.IsAlias() {
			log.Fatalf("invalid %s", name)
		}
		n, ok := t.Type().(*types.Named)
		if !ok || n.NumMethods() != 0 || n.TypeParams().Len() != 0 || dataShape(n.Underlying()) != shape {
			log.Fatalf("unexpected public contract: %s", name)
		}
		return nil
	}
	if name == "PluginProcessOptions" && moved[sdk.Scope().Lookup("PluginProcess")] {
		proc := importedPackage(sdk, oldProcessPath)
		if proc == nil || proc.Scope().Lookup("Options") == nil {
			log.Fatal("missing plugin process options in baseline")
		}
		checkDataType(proc.Scope().Lookup("Options"), after)
		return nil
	}
	if name == "SyncError" && moved[sdk.Scope().Lookup("RestoreSyncResult")] {
		checkSyncError(sdk.Scope().Lookup("Error"), after)
		return nil
	}
	if name == "Settings" {
		checkSettingsData(before, after)
		return nil
	}
	if !movedConstant(before, moved) {
		log.Fatalf("unexpected public contract: %s", name)
	}
	return before
}

// The restore snapshot retains the public fields of the SDK error, without
// its private cause or methods. Only the initial move uses this projection.
func checkSyncError(before, after types.Object) {
	if before == nil {
		log.Fatal("missing SDK Error")
	}
	st, ok := before.Type().Underlying().(*types.Struct)
	if !ok {
		log.Fatal("expected an SDK Error struct")
	}
	var fields []*types.Var
	var tags []string
	for i := range st.NumFields() {
		if f := st.Field(i); f.Exported() {
			fields = append(fields, f)
			tags = append(tags, st.Tag(i))
		}
	}
	data := types.NewTypeName(token.NoPos, before.Pkg(), "SyncError", nil)
	types.NewNamed(data, types.NewStruct(fields, tags), nil)
	checkDataType(data, after)
}

// Settings keeps Validate on the SDK type. Compare only the fields with
// api.Settings. checkCompatibility checks the SDK method and identity.
func checkSettingsData(before, after types.Object) {
	t, ok := before.(*types.TypeName)
	if !ok || t.IsAlias() {
		log.Fatal("expected a defined SDK Settings type")
	}
	data := types.NewTypeName(token.NoPos, t.Pkg(), t.Name(), nil)
	types.NewNamed(data, t.Type().Underlying(), nil)
	checkDataType(data, after)
}

// Most constants move with their named enum. Device state strings and the
// compatibility version have primitive types in the original SDK.
func movedConstant(obj types.Object, moved map[types.Object]bool) bool {
	c, ok := obj.(*types.Const)
	if !ok {
		return false
	}
	if named, ok := c.Type().(*types.Named); ok {
		return moved[named.Obj()]
	}
	switch c.Name() {
	case "DeviceTrustPending", "DeviceTrustTrusted", "BindingPending", "BindingAuthorized", "PeerDevice", "PeerChannel", "SyncCompatibilityVersion":
		return moved[c.Pkg().Scope().Lookup("Device")]
	}
	return false
}

func ownerQualifier(pkg *types.Package) string {
	if pkg.Path() == oldDirectoryPath {
		return directoryPath
	}
	if pkg.Path() == root || pkg.Path() == contractPath {
		return ""
	}
	return pkg.Path()
}

// apidiff ignores struct tags. Compare the full shape, including field order
// and JSON tags, relative to each owner. Include receiver kind and method signatures.
func checkDataType(before, after types.Object) {
	shape := func(obj types.Object) string {
		t, ok := obj.(*types.TypeName)
		if !ok || t.IsAlias() {
			return ""
		}
		n, ok := t.Type().(*types.Named)
		if !ok || n.TypeParams().Len() != 0 {
			return ""
		}
		var methods []string
		for m := range n.Methods() {
			// Private helpers such as HostCapabilities.clone belong to the implementation.
			if !m.Exported() {
				continue
			}
			sig := m.Signature()
			methods = append(methods, types.TypeString(sig.Recv().Type(), ownerQualifier)+"."+m.Name()+types.TypeString(sig, ownerQualifier))
		}
		slices.Sort(methods)
		return dataShape(n.Underlying()) + " " + strings.Join(methods, " ")
	}
	want := shape(before)
	// Project only the approved opt-in clipboard additions onto older SDKs.
	// All previous fields, methods and tags must match exactly.
	if want != "" && want != shape(after) && (before.Pkg().Path() == contractPath || before.Pkg().Path() == root) {
		switch before.Name() {
		case "Observation":
			if before.Pkg().Path() == contractPath && !strings.Contains(want, ";AppleHandoff ") && strings.Contains(shape(after), ";AppleHandoff ") {
				want = strings.Replace(want, ";LocalOnly ", `;AppleHandoff bool "json:\",omitempty\"";LocalOnly `, 1)
			}
		case "ApplyHistoryRequest":
			if !strings.Contains(want, ";AsImage ") {
				want = strings.Replace(want, "}", `;AsImage bool "json:\"as_image,omitempty\""}`, 1)
			}
		case "ApplyTicket":
			want = strings.Replace(want, "}", `;DerivePNG bool "json:\"derive_png,omitempty\""}`, 1)
		case "HostCapabilities":
			if !strings.Contains(want, ";DerivePNGFrom ") && strings.Contains(shape(after), ";DerivePNGFrom ") {
				want = strings.Replace(want, "}", `;DerivePNGFrom []string "json:\"derive_png_from,omitempty\""}`, 1)
			}
			if strings.HasPrefix(shape(after), "struct{AutoLANReview ") {
				want = strings.Replace(want, "struct{ReadFormats ", `struct{AutoLANReview bool "json:\"auto_lan_review_v1,omitempty\"";ReadFormats `, 1)
			}
		}
	}
	// Local audit became opt-in. Preserve the exact shape of every existing field.
	if before.Name() == "AuditOptions" && before.Pkg().Path() == contractPath && strings.HasPrefix(want, `struct{Disabled bool "";`) {
		want = strings.Replace(want, "struct{", `struct{Enabled bool "";`, 1)
	}
	if before.Name() == "RestoreSyncResult" && before.Pkg().Path() == root {
		want = strings.Replace(want, ";SyncError *Error ", ";SyncError *SyncError ", 1)
	}
	// New clients can explicitly include LAN when approving a ticket.
	// Preserve every pre-existing field and require the exact new type.
	if before.Name() == "ApproveDeviceRequest" && before.Pkg().Path() == contractPath && strings.HasPrefix(want, "struct{ID ") && strings.HasPrefix(shape(after), "struct{PairingScope ") {
		want = strings.Replace(want, "struct{", `struct{PairingScope string "";`, 1)
	}
	// The approved history contract places the occurrence immediately
	// before last use. Keep the exact comparison on subsequent revisions.
	if before.Name() == "HistoryItem" && before.Pkg().Path() == contractPath &&
		!strings.Contains(want, ";LastSeenAtMs ") && strings.Contains(shape(after), ";LastSeenAtMs ") {
		want = strings.Replace(want, ";LastUsedAtMs ", `;LastSeenAtMs int64 "json:\"last_seen_at_ms\"";LastUsedAtMs `, 1)
	}
	// 0058 adds only these three optional request fields to Device. Once
	// present in the baseline, they receive the ordinary exact comparison.
	if before.Name() == "Device" && before.Pkg().Path() == contractPath && strings.HasPrefix(want, "struct{ID ") && strings.HasPrefix(shape(after), "struct{LANRequestID ") {
		want = strings.Replace(want, "struct{", `struct{LANRequestID string "json:\"lan_request_id,omitempty\"";LANRequestExpiresMS int64 "json:\"lan_request_expires_ms,omitempty\"";LANRequestSent bool "json:\"lan_request_sent,omitempty\"";`, 1)
	}
	if before.Name() == "Device" && before.Pkg().Path() == contractPath && !strings.Contains(want, ";LANRequestAutomatic ") && strings.Contains(shape(after), ";LANRequestAutomatic ") {
		want = strings.Replace(want, ";LANRequestSent ", `;LANRequestAutomatic bool "json:\"lan_request_automatic,omitempty\"";LANRequestSent `, 1)
	}
	// 0078 M6 adds the two optional restore fields together. Do not
	// accept changes to existing approval fields or to either JSON tag.
	if before.Name() == "Device" && before.Pkg().Path() == contractPath && !strings.Contains(want, ";LANRearmID ") && strings.Contains(shape(after), ";LANRearmID ") {
		want = strings.Replace(want, ";LANRequestAutomatic ", `;LANRearmID string "json:\"lan_rearm_id,omitempty\"";LANRequestRestore bool "json:\"lan_request_restore,omitempty\"";LANRequestAutomatic `, 1)
	}
	if want == "" || want != shape(after) {
		log.Fatalf("public contract changed: %s", before.Name())
	}
}

// Resolve field aliases such as engine.SourceApplication without erasing
// the identity of the named type they refer to.
func dataShape(t types.Type) string {
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		if t.Obj().Pkg() != nil && t.Obj().Pkg().Path() == oldProcessPath && t.Obj().Name() == "Options" {
			return "PluginProcessOptions"
		}
		if t.Obj().Pkg() != nil && t.Obj().Pkg().Path() == oldAuditPath && (t.Obj().Name() == "ReceivePath" || t.Obj().Name() == "ReceiveTransfer") {
			return "Audit" + t.Obj().Name()
		}
		return types.TypeString(t, ownerQualifier)
	case *types.Pointer:
		return "*" + dataShape(t.Elem())
	case *types.Struct:
		var fields []string
		for i := range t.NumFields() {
			field := t.Field(i)
			name := field.Name()
			if field.Embedded() {
				name = "embedded " + name
			}
			fields = append(fields, name+" "+dataShape(field.Type())+" "+strconv.Quote(t.Tag(i)))
		}
		return "struct{" + strings.Join(fields, ";") + "}"
	default:
		return types.TypeString(t, ownerQualifier)
	}
}

type packageImports map[string]*types.Package

func (p packageImports) Import(path string) (*types.Package, error) { return p[path], nil }
