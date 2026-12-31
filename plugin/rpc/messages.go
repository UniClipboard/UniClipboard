package rpc

import (
	"encoding/json"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/uniclipboard/unic/sourceapp"
)

// Limits are the negotiated transport bounds.
type Limits struct {
	ControlBytes      int `json:"control_bytes"`
	DataBytes         int `json:"data_bytes"`
	StreamWindowBytes int `json:"stream_window_bytes"`
	MaxStreams        int `json:"max_streams"`
	MaxRequests       int `json:"max_requests"`
}

// DefaultLimits are both the default offer and the hard upper bounds.
var DefaultLimits = Limits{ControlBytes: 1 << 20, DataBytes: 64 << 10, StreamWindowBytes: 1 << 20, MaxStreams: 32, MaxRequests: 128}

const (
	// SessionStreamBudget bounds granted-but-unconsumed stream bytes.
	SessionStreamBudget = 8 << 20
	MinControlBytes     = 4096
	MinDataBytes        = 1024
	MinWindowBytes      = 64 << 10
	MinRequests         = 4
)

// Validate checks l against the schema minimum and maximum values.
func (l Limits) Validate() error {
	h := DefaultLimits
	if l.ControlBytes < MinControlBytes || l.ControlBytes > h.ControlBytes ||
		l.DataBytes < MinDataBytes || l.DataBytes > h.DataBytes ||
		l.StreamWindowBytes < MinWindowBytes || l.StreamWindowBytes > h.StreamWindowBytes ||
		l.MaxStreams < 1 || l.MaxStreams > h.MaxStreams ||
		l.MaxRequests < MinRequests || l.MaxRequests > h.MaxRequests {
		return protoErr("limits out of range")
	}
	return nil
}

// Negotiate returns the element-wise minimum.
func Negotiate(a, b Limits) Limits {
	return Limits{
		ControlBytes: min(a.ControlBytes, b.ControlBytes), DataBytes: min(a.DataBytes, b.DataBytes),
		StreamWindowBytes: min(a.StreamWindowBytes, b.StreamWindowBytes),
		MaxStreams:        min(a.MaxStreams, b.MaxStreams), MaxRequests: min(a.MaxRequests, b.MaxRequests),
	}
}

// ActionCueMatch is the wire form of zero-wake declarative cue predicates.
type ActionCueMatch struct {
	RequiredTags []string `json:"required_tags,omitempty"`
	Regex        string   `json:"regex,omitempty"`
	MinBytes     int64    `json:"min_bytes,omitempty"`
	MaxBytes     int64    `json:"max_bytes,omitempty"`
	MIME         []string `json:"mime,omitempty"`
}

// ActionCueSpec is the wire form of declarative cue matching metadata.
type ActionCueSpec struct {
	Origins  []string        `json:"origins,omitempty"`
	Priority int             `json:"priority,omitempty"`
	Match    *ActionCueMatch `json:"match,omitempty"`
}

// ActionSpec is the wire form of a declared action.
type ActionSpec struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Icon        string         `json:"icon,omitempty"`
	Accepts     []string       `json:"accepts"`
	Effect      string         `json:"effect,omitempty"`
	Placements  []string       `json:"placements"`
	PostActions []string       `json:"post_actions,omitempty"`
	Cue         *ActionCueSpec `json:"cue,omitempty"`
	TimeoutMS   int64          `json:"timeout_ms,omitempty"`
}

// EnricherSpec is the wire form of a declared enricher capability.
type EnricherSpec struct {
	Accepts      []string `json:"accepts"`
	RequiredTags []string `json:"required_tags,omitempty"`
	Triggers     []string `json:"triggers"`
	Annotations  []string `json:"annotations,omitempty"`
	TimeoutMS    int64    `json:"timeout_ms,omitempty"`
}

// Spec is the wire form of a plugin description.
type Spec struct {
	ManagementSHA256 string   `json:"management_sha256,omitempty"`
	ID               string   `json:"id"`
	Version          string   `json:"version"`
	APIVersion       int      `json:"api_version"`
	SettingsSHA256   string   `json:"settings_sha256,omitempty"`
	Capabilities     []string `json:"capabilities"`
	ProcessorStage   string   `json:"processor_stage,omitempty"`
	TransportKind    string   `json:"transport_kind,omitempty"`
	// ExternalChannels and RemoteRevocation describe an external-channel sync
	// backend (decision 0009).
	ExternalChannels bool          `json:"external_channels,omitempty"`
	RemoteRevocation bool          `json:"remote_revocation,omitempty"`
	Actions          []ActionSpec  `json:"actions,omitempty"`
	Enricher         *EnricherSpec `json:"enricher,omitempty"`
}

func normProcessorStage(stage string) string {
	if stage == "" {
		return "annotate"
	}
	return stage
}

func normActionEffect(effect string) string {
	if effect == "" {
		return "commit_text"
	}
	return effect
}

// Equal compares ID, version, API, capabilities (as a set), processor stage, actions and enricher.
func (s Spec) Equal(o Spec) bool {
	if s.ManagementSHA256 != o.ManagementSHA256 || s.ID != o.ID || s.Version != o.Version || s.APIVersion != o.APIVersion || s.SettingsSHA256 != o.SettingsSHA256 || normProcessorStage(s.ProcessorStage) != normProcessorStage(o.ProcessorStage) || s.TransportKind != o.TransportKind || s.ExternalChannels != o.ExternalChannels || s.RemoteRevocation != o.RemoteRevocation {
		return false
	}
	norm := func(c []string) []string { return slices.Sorted(slices.Values(c)) }
	if !slices.Equal(norm(s.Capabilities), norm(o.Capabilities)) || len(s.Actions) != len(o.Actions) {
		return false
	}
	for i, a := range s.Actions {
		b := o.Actions[i]
		if a.ID != b.ID || a.Title != b.Title || a.Icon != b.Icon || normActionEffect(a.Effect) != normActionEffect(b.Effect) || a.TimeoutMS != b.TimeoutMS || !slices.Equal(a.Accepts, b.Accepts) || !slices.Equal(a.Placements, b.Placements) || !slices.Equal(a.PostActions, b.PostActions) {
			return false
		}
		if (a.Cue == nil) != (b.Cue == nil) {
			return false
		}
		if a.Cue != nil {
			if a.Cue.Priority != b.Cue.Priority ||
				!slices.Equal(norm(a.Cue.Origins), norm(b.Cue.Origins)) {
				return false
			}
			am, bm := a.Cue.Match, b.Cue.Match
			if (am == nil) != (bm == nil) {
				return false
			}
			if am != nil {
				if am.Regex != bm.Regex || am.MinBytes != bm.MinBytes || am.MaxBytes != bm.MaxBytes ||
					!slices.Equal(norm(am.RequiredTags), norm(bm.RequiredTags)) ||
					!slices.Equal(norm(am.MIME), norm(bm.MIME)) {
					return false
				}
			}
		}
	}
	if (s.Enricher == nil) != (o.Enricher == nil) {
		return false
	}
	if s.Enricher != nil {
		a, b := s.Enricher, o.Enricher
		if a.TimeoutMS != b.TimeoutMS ||
			!slices.Equal(norm(a.Accepts), norm(b.Accepts)) ||
			!slices.Equal(norm(a.RequiredTags), norm(b.RequiredTags)) ||
			!slices.Equal(norm(a.Triggers), norm(b.Triggers)) ||
			!slices.Equal(norm(a.Annotations), norm(b.Annotations)) {
			return false
		}
	}
	return true
}

type Hello struct {
	Protocol     int    `json:"protocol"`
	Nonce        string `json:"nonce"`
	ExpectedSpec Spec   `json:"expected_spec"`
	Limits       Limits `json:"limits"`
}

type HelloAck struct {
	Protocol int    `json:"protocol"`
	Nonce    string `json:"nonce"`
	Spec     Spec   `json:"spec"`
	Limits   Limits `json:"limits"`
}

// Method names.
const (
	MethodManage          = "plugin.manage"
	MethodInit            = "plugin.init"
	MethodStart           = "plugin.start"
	MethodClose           = "plugin.close"
	MethodProcess         = "plugin.process"
	MethodRunAction       = "plugin.run_action"
	MethodOpenActionPart  = "action.open_part"
	MethodCloseActionPart = "action.close_part"
	MethodEnrich          = "plugin.enrich"
	MethodOpenEnrichPart  = "enrich.open_part"
	MethodCloseEnrichPart = "enrich.close_part"
	MethodOnEvent         = "plugin.on_event"
	MethodNotify          = "host.notify"

	// External-channel sync backend profile (sync-backend-contract §6a).
	MethodSubmit           = "backend.submit"            // Engine→plugin
	MethodPairChannel      = "backend.pair_channel"      // Engine→plugin
	MethodResolveChannel   = "backend.resolve_channel"   // plugin→Engine
	MethodLeaveChannel     = "backend.leave_channel"     // Engine→plugin
	MethodRegister         = "backend.register"          // plugin→Engine
	MethodReport           = "backend.report"            // plugin→Engine
	MethodReceive          = "backend.receive"           // plugin→Engine
	MethodAuthorizeChannel = "backend.authorize_channel" // plugin→Engine
	MethodStream           = "stream.open"
)

const (
	MinTimeoutMs = 1
	MaxTimeoutMs = 300000
	MaxNesting   = 4
)

type Request struct {
	Method    string          `json:"method"`
	TimeoutMs U64             `json:"timeout_ms"`
	Parent    U64             `json:"parent_request_id"`
	Params    json.RawMessage `json:"params"`
}

type Response struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ErrorBody      `json:"error,omitempty"`
}

func (r Response) validate() error {
	if r.OK && (r.Error != nil || len(r.Result) == 0) {
		return protoErr("malformed success response")
	}
	if !r.OK && (r.Error == nil || len(r.Result) != 0) {
		return protoErr("malformed error response")
	}
	return nil
}

// Stable error codes; the wire never carries free text.
const (
	CodeInvalidArgument = "invalid_argument"
	CodeInvalidConfig   = "invalid_config"
	CodeInvalidState    = "invalid_state"
	CodeUnsupported     = "unsupported"
	CodePermission      = "permission_denied"
	CodeNotFound        = "not_found"
	CodeConflict        = "conflict"
	CodeLimitExceeded   = "limit_exceeded"
	CodeExhausted       = "resource_exhausted"
	CodeUnavailable     = "unavailable"
	CodeTimeout         = "timeout"
	CodeCancelled       = "cancelled"
	CodePanic           = "plugin_panic"
	CodeInternal        = "internal"
)

var knownCodes = []string{"invalid_argument", "invalid_config", "invalid_state", "unsupported", "permission_denied", "not_found",
	"resource_expired", "conflict", "limit_exceeded", "resource_exhausted", "unavailable", "timeout", "cancelled", "plugin_panic",
	"internal", "identity_mismatch", "protocol_mismatch", "sync_disabled", "suspended", "no_targets", "source_changed",
	"bad_proof", "bad_pair_proof", "replay", "binding_mismatch"}

// ErrorBody is the wire error.
type ErrorBody struct {
	Code         string `json:"code"`
	Retryable    bool   `json:"retryable"`
	RetryAfterMs U64    `json:"retry_after_ms"`
}

// Error is the error returned by calls and handlers. Its text is only the
// stable code.
type Error struct {
	Code         string
	Retryable    bool
	RetryAfterMs uint64
}

func (e *Error) Error() string { return "plugin rpc: " + e.Code }

// NewError returns an error carrying only a stable code.
func NewError(code string) *Error { return &Error{Code: code} }

func (e *Error) body() *ErrorBody {
	code := e.Code
	if !slices.Contains(knownCodes, code) {
		code = CodeInternal
	}
	return &ErrorBody{Code: code, Retryable: e.Retryable, RetryAfterMs: U64(e.RetryAfterMs)}
}

func (b ErrorBody) err() *Error {
	return &Error{Code: b.Code, Retryable: b.Retryable, RetryAfterMs: uint64(b.RetryAfterMs)}
}

// Stream purposes valid for ordinary plugins.
const (
	PurposeProcessText = "process_text"
	PurposeActionText  = "action_text"
	PurposeActionPart  = "action_part"
	PurposeEnrichText  = "enrich_text"
	PurposeEnrichPart  = "enrich_part"
	PurposeEnrichAsset = "enrich_asset"
	// Sync backends only.
	PurposeSyncPart    = "sync_part"    // Engine→plugin, content to send
	PurposeReceivePart = "receive_part" // plugin→Engine, content that arrived
)

// Limits of the external-channel profile.
const (
	MaxSyncParts    = 8
	MaxSyncBytes    = 16 << 20 // total in-memory bytes per submit or receive
	MaxSyncTargets  = 1024
	MaxIDBytes      = 128
	MaxReceiveParts = 8
)

type SubmitPart struct {
	MIME   string     `json:"mime"`
	Size   U64        `json:"size"`
	Stream StreamDesc `json:"stream"`
}

// Submit asks the backend to send Parts to Targets (enabled channel IDs).
type Submit struct {
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	TransferID        string                 `json:"transfer_id"`
	TimestampMs       U64                    `json:"timestamp_ms"`
	Targets           []string               `json:"targets"`
	Parts             []SubmitPart           `json:"parts"`
}

type SubmitResult struct {
	Queued bool `json:"queued"`
}

type LeaveChannel struct {
	ChannelID string `json:"channel_id"`
}

type AuthorizeChannel struct {
	ChannelID string `json:"channel_id"`
	MIME      string `json:"mime"`
}

type AuthorizeChannelResult struct {
	Allowed bool `json:"allowed"`
}

type Register struct {
	TransferID string   `json:"transfer_id"`
	Targets    []string `json:"targets"`
}

// Report states: queued, sending, sent, superseded, failed. Cause is dropped
// by the Engine; only the state is kept.
type Report struct {
	TransferID string `json:"transfer_id"`
	Target     string `json:"target"`
	State      string `json:"state"`
}

type ReceivePart struct {
	MIME   string     `json:"mime"`
	Stream StreamDesc `json:"stream"`
}

type Receive struct {
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	ChannelID         string                 `json:"channel_id"`
	Transfer          string                 `json:"transfer"`
	View              string                 `json:"view"`
	Parts             []ReceivePart          `json:"parts"`
}

// StreamDesc describes a binary stream; it never carries a path.
type StreamDesc struct {
	StreamID U64    `json:"stream_id"`
	Size     U64    `json:"size"`
	Purpose  string `json:"purpose"`
}

type Window struct {
	CreditBytes U64 `json:"credit_bytes"`
}

type End struct {
	OK   bool `json:"ok"`
	Size U64  `json:"size"`
}

type Empty struct{}

type Init struct {
	Config map[string]any `json:"config"`
	Events []string       `json:"events"`
}

type Notify struct {
	Message string `json:"message"`
}

type Origin struct {
	Kind     string `json:"kind"`
	DeviceID string `json:"device_id"`
	PluginID string `json:"plugin_id"`
}

type File struct {
	Name string `json:"name"`
	Size U64    `json:"size"`
}

type Item struct {
	ID                string                 `json:"id"`
	Type              string                 `json:"type"`
	Text              *StreamDesc            `json:"text"`
	Formats           []string               `json:"formats"`
	Origin            Origin                 `json:"origin"`
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	Files             []File                 `json:"files"`
}

type Policy struct {
	Persist     bool     `json:"persist"`
	Sync        bool     `json:"sync"`
	ExpiresAtMs U64      `json:"expires_at_ms"`
	Tags        []string `json:"tags"`
}

type Process struct {
	Event      string `json:"event"`
	Generation U64    `json:"generation"`
	Item       Item   `json:"item"`
	Policy     Policy `json:"policy"`
}

// Patch is a processor result. Absent fields keep the current value; it
// cannot carry content.
type Patch struct {
	Generation    U64       `json:"generation"`
	Persist       *bool     `json:"persist,omitempty"`
	Sync          *bool     `json:"sync,omitempty"`
	ExpireAfterMs *U64      `json:"expire_after_ms,omitempty"`
	Tags          *[]string `json:"tags,omitempty"`
}

type ActionRun struct {
	ActionID   string       `json:"action_id"`
	Generation U64          `json:"generation"`
	Item       Item         `json:"item"`
	Parts      []ActionPart `json:"parts,omitempty"`
}

type ActionPart struct {
	MIME string `json:"mime"`
	File bool   `json:"file"`
	Name string `json:"name"`
	Size U64    `json:"size"`
}
type OpenActionPart struct {
	Index int `json:"index"`
}

type ActionExportFile struct {
	PartIndex     int    `json:"part_index"`
	SuggestedName string `json:"suggested_name"`
	MIME          string `json:"mime"`
}

type ActionResult struct {
	Generation U64               `json:"generation"`
	Effect     string            `json:"effect,omitempty"`
	Text       *StreamDesc       `json:"text,omitempty"`
	URL        string            `json:"url,omitempty"`
	Notice     string            `json:"notice,omitempty"`
	Export     *ActionExportFile `json:"export,omitempty"`
}

const (
	MaxTags      = 32
	MaxTagBytes  = 64
	MaxActionLen = 64 << 20
)

func validUTF8(s string, max int) bool { return len(s) <= max && utf8.ValidString(s) }

func (d StreamDesc) validate(purpose string) error {
	if d.StreamID == 0 || d.Purpose != purpose {
		return protoErr("bad stream description")
	}
	return nil
}

// Validate checks semantic rules a JSON Schema cannot express.
func (p Process) Validate() error {
	if p.Event != "clipboard.captured" && p.Event != "clipboard.received" {
		return protoErr("bad event")
	}
	if err := p.Item.Validate(); err != nil {
		return err
	}
	return p.Policy.validate()
}

func (p Policy) validate() error {
	if len(p.Tags) > MaxTags {
		return protoErr("too many tags")
	}
	for _, t := range p.Tags {
		if t == "" || !validUTF8(t, MaxTagBytes) {
			return protoErr("bad tag")
		}
	}
	return nil
}

// Validate checks an item snapshot.
func (i Item) Validate() error { return i.validateText(PurposeProcessText) }

func (i Item) validateText(textPurpose string) error {
	if i.SourceApplication.Validate() != nil {
		return NewError(CodeInvalidArgument)
	}
	if i.ID == "" || len(i.ID) > 128 {
		return protoErr("bad item id")
	}
	switch i.Type {
	case "text", "image", "files", "directory", "directory_reference":
	default:
		return protoErr("bad item type")
	}
	switch i.Origin.Kind {
	case "local_system", "remote_device", "action", "explicit", "external", "migration":
	default:
		return protoErr("bad origin")
	}
	if i.Text != nil {
		if err := i.Text.validate(textPurpose); err != nil {
			return err
		}
	}
	if len(i.Formats) > 4096 || len(i.Files) > 4096 {
		return protoErr("too many entries")
	}
	return nil
}

// Validate checks a patch before the engine applies it.
func (p Patch) Validate() error {
	if p.ExpireAfterMs != nil && (*p.ExpireAfterMs == 0 || *p.ExpireAfterMs > U64(1<<63-1)/1_000_000) {
		return NewError(CodeInvalidArgument)
	}
	if p.Tags != nil {
		if err := (Policy{Tags: *p.Tags}).validate(); err != nil {
			return NewError(CodeInvalidArgument)
		}
		seen := map[string]bool{}
		for _, t := range *p.Tags {
			if seen[t] {
				return NewError(CodeInvalidArgument)
			}
			seen[t] = true
		}
	}
	return nil
}

var actionIDRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func (r ActionRun) Validate() error {
	if len(r.ActionID) > 64 || !actionIDRe.MatchString(r.ActionID) {
		return protoErr("bad action id")
	}
	if len(r.Parts) > 4096 {
		return protoErr("too many action parts")
	}
	for _, p := range r.Parts {
		if p.Size > U64(1<<63-1) || len(p.MIME) > 256 || !utf8.ValidString(p.MIME) || len(p.Name) > 4096 || !utf8.ValidString(p.Name) {
			return protoErr("bad action part")
		}
	}
	return r.Item.Validate()
}

func (w Window) validate() error {
	if w.CreditBytes == 0 {
		return protoErr("zero credit")
	}
	return nil
}

// Event is the payload of plugin.on_event: a read-only notification.
type Event struct {
	Kind   string `json:"kind"`
	ItemID string `json:"item_id"`
	AtMs   U64    `json:"at_ms"`
}

// Validate checks bounds only; the receiving side decides which kinds it knows.
func (e Event) Validate() error {
	if e.Kind == "" || len(e.Kind) > 128 || len(e.ItemID) > 128 {
		return protoErr("bad event")
	}
	return nil
}

func validID(s string) bool { return s != "" && len(s) <= MaxIDBytes && utf8.ValidString(s) }

func validIDs(ids []string) bool {
	if len(ids) == 0 || len(ids) > MaxSyncTargets {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func validMIME(s string) bool { return s != "" && len(s) <= 128 && utf8.ValidString(s) }

// Validate checks structure, purposes and the in-memory size cap.
func (s Submit) Validate() error {
	if s.SourceApplication.Validate() != nil {
		return NewError(CodeInvalidArgument)
	}
	if !validID(s.TransferID) || !validIDs(s.Targets) || len(s.Parts) == 0 || len(s.Parts) > MaxSyncParts {
		return NewError(CodeInvalidArgument)
	}
	var total uint64
	for _, p := range s.Parts {
		if !validMIME(p.MIME) || p.Stream.Purpose != PurposeSyncPart || p.Size != p.Stream.Size {
			return NewError(CodeInvalidArgument)
		}
		total += uint64(p.Size)
		if uint64(p.Size) > MaxSyncBytes || total > MaxSyncBytes {
			return NewError(CodeInvalidArgument)
		}
	}
	return nil
}

func (l LeaveChannel) Validate() error {
	if !validID(l.ChannelID) {
		return NewError(CodeInvalidArgument)
	}
	return nil
}

func (r Register) Validate() error {
	if !validID(r.TransferID) || !validIDs(r.Targets) {
		return NewError(CodeInvalidArgument)
	}
	return nil
}

func (r Report) Validate() error {
	switch r.State {
	case "queued", "sending", "sent", "superseded", "failed":
	default:
		return NewError(CodeInvalidArgument)
	}
	if !validID(r.TransferID) || !validID(r.Target) {
		return NewError(CodeInvalidArgument)
	}
	return nil
}

func (r Receive) Validate() error {
	if r.SourceApplication.Validate() != nil {
		return NewError(CodeInvalidArgument)
	}
	if !validID(r.ChannelID) || !validID(r.Transfer) || !validID(r.View) || len(r.Parts) == 0 || len(r.Parts) > MaxReceiveParts {
		return NewError(CodeInvalidArgument)
	}
	var total uint64
	for _, p := range r.Parts {
		if !validMIME(p.MIME) || p.Stream.Purpose != PurposeReceivePart {
			return NewError(CodeInvalidArgument)
		}
		total += uint64(p.Stream.Size)
		if uint64(p.Stream.Size) > MaxSyncBytes || total > MaxSyncBytes {
			return NewError(CodeInvalidArgument)
		}
	}
	return nil
}

// ManagementRequest encodes revisions as canonical decimal strings.
type ManagementRequest struct {
	Method      string `json:"method"`
	Operation   string `json:"operation,omitempty"`
	Run         string `json:"run,omitempty"`
	Request     string `json:"request,omitempty"`
	Revision    U64    `json:"revision,omitempty"`
	Step        string `json:"step,omitempty"`
	Acknowledge bool   `json:"acknowledge,omitempty"`
	Input       string `json:"input,omitempty"`
}
