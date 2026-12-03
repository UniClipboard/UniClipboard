// Package plugin is the public contract between the engine and its plugins.
// It does not import the engine; the engine adapts these types. See
// docs/contracts/plugin-contract.md.
package plugin

import (
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/sourceapp"
)

// Capabilities a plugin may declare.
const (
	CapProcessor = "processor" // annotates clipboard items automatically
	CapAction    = "action"    // transforms content when the user asks
	CapObserver  = "observer"  // is told, read-only, about committed history changes
	// CapSyncBackend carries clipboard content between devices. Declaring it
	// needs a TransportKind; the engine loads such plugins from P5 on.
	CapSyncBackend = "sync_backend"
	// CapEnricher asynchronously derives searchable text, tags and versioned
	// preview annotations after a history item commits.
	CapEnricher = "enricher"
)

// Processor stages control coarse execution order inside the processing
// pipeline. Guard processors always run before annotate processors regardless
// of plugins.order; plugins.order only orders plugins within the same stage.
const (
	ProcessorStageGuard    = "guard"    // pre-processing security/privacy filters
	ProcessorStageAnnotate = "annotate" // default: tagging, classification, metadata
)

// EffectiveProcessorStage normalizes an omitted processor stage to "annotate".
func EffectiveProcessorStage(stage string) string {
	if stage == "" {
		return ProcessorStageAnnotate
	}
	return stage
}

// Enricher trigger sources.
const (
	EnrichTriggerOnCommit = "on_commit"
	EnrichTriggerOnDemand = "on_demand"
	EnrichTriggerManual   = "manual"
)

// Enricher completion statuses.
const (
	EnrichStatusOK      = "ok"
	EnrichStatusSkipped = "skipped"
)

// Standard versioned preview annotation types.
const (
	AnnotationLinkPreviewV1 = "link_preview.v1"
)

// Transport kinds of a sync backend.
const (
	TransportPeerSessions = "peer_sessions" // direct sessions with paired devices
	TransportObjectStore  = "object_store"  // a shared store such as WebDAV
)

// Events a processor can subscribe to.
const (
	EventCaptured = "clipboard.captured"
	EventReceived = "clipboard.received"
)

// Events an observer can subscribe to. They carry the history ID only, never
// content, and are hints: losing one loses nothing a query would not show.
const (
	EventCommitted   = "clipboard.committed" // an item entered the history
	EventUpdated     = "clipboard.updated"   // its tags or expiry changed
	EventDeleted     = "clipboard.deleted"   // the user deleted it, or it was evicted
	EventExpired     = "clipboard.expired"   // it reached its expiry
	EventPasted      = "clipboard.pasted"    // the user applied it through the host's UI; direct system pastes are not observable
	EventAppStarted  = "app.started"         // the engine is running; ItemID is empty
	EventAppShutdown = "app.shutdown"        // the engine is stopping; ItemID is empty
)

// Spec identifies a plugin and what it offers.
type Spec struct {
	ID             string // e.g. "example.texttools"
	Version        string
	APIVersion     int    // 1
	SettingsSHA256 string // SHA-256 of the published static settings schema
	Capabilities   []string
	// ProcessorStage selects the processing sub-stage ("guard" or "annotate";
	// empty defaults to "annotate"). Only valid with CapProcessor.
	ProcessorStage string
	// TransportKind is for sync backends only; other plugins leave it empty.
	TransportKind string
	Actions       []ActionSpec // only with CapAction
	// Enricher describes post-commit async enrichment; only with CapEnricher.
	Enricher *EnricherSpec
	// ExternalChannels (sync backends only) says the backend's peers are
	// external channels (decision 0009), not unic devices: no key, no
	// fingerprint, authorized by being enabled. Its targets are channel IDs
	// the engine gives it in SyncView.Targets.
	ExternalChannels bool
	// RemoteRevocation (external-channel backends only) says the backend can
	// remove this device from the remote group when a channel is removed.
	RemoteRevocation bool
}

// Action placements declare where a host may expose a user-invoked action.
// Hosts render the placements they support and ignore unsupported ones.
const (
	ActionPlacementHistoryItemMenu = "history.item_menu"
	ActionPlacementHistoryToolbar  = "history.toolbar"
	ActionPlacementQuickPanel      = "quick_panel"
	ActionPlacementCue             = "cue"
)

// Action effects declare the bounded result kind produced by RunAction.
const (
	ActionEffectCommitText = "commit_text" // default when omitted
	ActionEffectOpen       = "open"        // unified host-open intent (URI, safe file, or reveal in folder)
)

// EffectiveActionEffect normalizes an omitted action effect to "commit_text".
func EffectiveActionEffect(effect string) string {
	if effect == "" {
		return ActionEffectCommitText
	}
	return effect
}

// OpenTargetKind values supplied by a plugin calling ActionContext.Open.
const (
	OpenTargetURI        = "uri"         // http(s), mailto, or allowlisted app deep-link URI
	OpenTargetItemFile   = "item_file"   // open the source history item's own safe non-executable file/image
	OpenTargetItemReveal = "item_reveal" // reveal the source history item's own file/directory in file manager
	OpenTargetPathReveal = "path_reveal" // reveal an existing local absolute path extracted from text
)

// OpenEffectTarget values returned in the resolved Engine ActionEffect for effect="open".
const (
	OpenEffectTargetURI    = "uri"    // validated URI to open with OS handler
	OpenEffectTargetFile   = "file"   // validated existing safe regular file to open with OS default app
	OpenEffectTargetReveal = "reveal" // validated existing file or directory path to reveal in file manager
)

// OpenTarget is the host-open intent supplied by an effect="open" Action.
type OpenTarget struct {
	Kind  string `json:"kind"`            // uri | item_file | item_reveal | path_reveal
	Value string `json:"value,omitempty"` // required for uri/path_reveal; must be empty for item_file/item_reveal
}

// MaxOpenValueBytes bounds the URI or path returned by an open action.
const MaxOpenValueBytes = 8192

var validActionIcons = []string{
	"chat", "code", "devices", "edit", "file", "filter", "folder", "globe",
	"image", "link", "lock", "package", "send", "shield", "tag", "text",
}

// ValidActionIcon reports whether name is a recognized bundled glyph name.
func ValidActionIcon(name string) bool {
	return slices.Contains(validActionIcons, name)
}

var allowedAppURISchemes = []string{
	"vscode", "vscode-insiders", "cursor", "obsidian", "notion", "figma",
	"linear", "slack", "discord", "tg", "zoommtg", "raycast", "iterm2",
	"warp", "zed", "weixin",
}

// AllowedAppURIScheme reports whether scheme is a recognized safe desktop app deep-link scheme.
func AllowedAppURIScheme(scheme string) bool {
	return slices.Contains(allowedAppURISchemes, strings.ToLower(scheme))
}

// ValidateOpenURI checks that raw is a non-empty, valid UTF-8 URI within
// MaxOpenValueBytes without control characters or whitespace, using http(s),
// mailto, or an allowlisted app deep-link scheme.
func ValidateOpenURI(raw string) error {
	if raw == "" || len(raw) > MaxOpenValueBytes || !utf8.ValidString(raw) {
		return ErrInvalidArgument
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return ErrInvalidArgument
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrInvalidArgument
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "http" || scheme == "https":
		if u.Host == "" || u.Hostname() == "" {
			return ErrInvalidArgument
		}
		return nil
	case scheme == "mailto":
		addr := strings.TrimSpace(u.Opaque)
		at := strings.IndexByte(addr, '@')
		if at <= 0 || at >= len(addr)-1 || strings.ContainsAny(addr, " \t\r\n") {
			return ErrInvalidArgument
		}
		return nil
	case AllowedAppURIScheme(scheme):
		if u.Host == "" && u.Opaque == "" && strings.TrimLeft(u.Path, "/") == "" {
			return ErrInvalidArgument
		}
		return nil
	default:
		return ErrInvalidArgument
	}
}

var blockedOpenFileExts = map[string]struct{}{
	".exe": {}, ".msi": {}, ".msix": {}, ".bat": {}, ".cmd": {}, ".com": {},
	".ps1": {}, ".vbs": {}, ".vbe": {}, ".js": {}, ".jse": {}, ".wsf": {},
	".wsh": {}, ".scr": {}, ".pif": {}, ".cpl": {}, ".reg": {}, ".lnk": {},
	".inf": {}, ".hta": {}, ".app": {}, ".command": {}, ".dmg": {}, ".pkg": {},
	".mpkg": {}, ".workflow": {}, ".action": {}, ".sh": {}, ".bash": {},
	".zsh": {}, ".ksh": {}, ".csh": {}, ".run": {}, ".appimage": {},
	".deb": {}, ".rpm": {}, ".jar": {}, ".py": {}, ".rb": {}, ".pl": {}, ".php": {},
}

// ValidateRevealPath checks that raw is a cleanable, existing absolute local path.
func ValidateRevealPath(raw string) error {
	if raw == "" || len(raw) > MaxOpenValueBytes || !utf8.ValidString(raw) {
		return ErrInvalidArgument
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return ErrInvalidArgument
		}
	}
	if !filepath.IsAbs(raw) {
		return ErrInvalidArgument
	}
	if _, err := os.Stat(filepath.Clean(raw)); err != nil {
		return ErrInvalidArgument
	}
	return nil
}

// ValidateOpenFilePath checks that raw is an existing absolute local regular
// file that is not an executable, script, or installer.
func ValidateOpenFilePath(raw string) error {
	if err := ValidateRevealPath(raw); err != nil {
		return err
	}
	cleaned := filepath.Clean(raw)
	info, err := os.Stat(cleaned)
	if err != nil || !info.Mode().IsRegular() {
		return ErrInvalidArgument
	}
	ext := strings.ToLower(filepath.Ext(cleaned))
	if _, blocked := blockedOpenFileExts[ext]; blocked {
		return ErrInvalidArgument
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0111 != 0 {
		return ErrInvalidArgument
	}
	return nil
}

// ValidateOpenTarget validates a plugin-supplied OpenTarget.
func ValidateOpenTarget(t OpenTarget) error {
	switch t.Kind {
	case OpenTargetURI:
		return ValidateOpenURI(t.Value)
	case OpenTargetPathReveal:
		return ValidateRevealPath(t.Value)
	case OpenTargetItemFile, OpenTargetItemReveal:
		if t.Value != "" {
			return ErrInvalidArgument
		}
		return nil
	default:
		return ErrInvalidArgument
	}
}

// Action post-actions declare bounded host follow-up behavior after an action
// commits its new history item. ActionPostNone is mutually exclusive with the
// other values.
const (
	ActionPostCopy    = "copy"
	ActionPostNotify  = "notify"
	ActionPostPresent = "present"
	ActionPostSelect  = "select"
	ActionPostNone    = "none"
)

// ActionCueSpec declares zero-wake matching metadata for an Action placed in "cue".
type ActionCueSpec struct {
	Origins      []string `json:"origins,omitempty" toml:"origins"`
	RequiredTags []string `json:"required_tags,omitempty" toml:"required_tags"`
	Priority     int      `json:"priority,omitempty" toml:"priority"`
}

// ActionSpec declares one user-invoked action. Its key outside the plugin is
// Spec.ID + "/" + ID.
type ActionSpec struct {
	ID          string         `json:"id" toml:"id"`
	Title       string         `json:"title" toml:"title"`
	Icon        string         `json:"icon,omitempty" toml:"icon"`
	Accepts     []string       `json:"accepts" toml:"accepts"`                     // text, image, files
	Effect      string         `json:"effect,omitempty" toml:"effect"`             // commit_text (default) | open
	Placements  []string       `json:"placements" toml:"placements"`               // required non-empty unique subset of ActionPlacement*
	PostActions []string       `json:"post_actions,omitempty" toml:"post_actions"` // required for commit_text; optional (none|notify) for open
	Cue         *ActionCueSpec `json:"cue,omitempty" toml:"cue"`                   // required iff Placements contains "cue"
	TimeoutMS   int64          `json:"timeout_ms,omitempty" toml:"timeout_ms"`     // zero: 10s; maximum: 300000
}

// Config holds plugin-specific settings as JSON values.
type Config map[string]any

// Host is what a plugin may ask of the application around it.
type Host interface {
	// Notify shows a short message to the user. It is rate limited and
	// dropped when nobody is listening.
	Notify(ctx context.Context, message string)
}

type Plugin interface {
	Spec() Spec
	Init(context.Context, Host, Config) error
	Start(context.Context) error
	Close(context.Context) error
}

// Processor annotates items as they are captured or received. It cannot
// change content.
type Processor interface {
	Plugin
	Process(context.Context, ProcessContext) error
}

// Event is one read-only notification for an observer.
type Event struct {
	Kind   string // one of the observer events
	ItemID string // history ID
	AtMs   int64
}

// Observer is told about history changes after they happened. Its errors are
// dropped; it can neither veto nor change anything.
type Observer interface {
	Plugin
	OnEvent(context.Context, Event) error
}

// Actor runs the actions it declared, only when a user asks.
type Actor interface {
	Plugin
	Run(context.Context, ActionContext) error
}

// EnricherSpec declares what committed items an enricher processes and what
// annotation types it may emit.
type EnricherSpec struct {
	Accepts      []string `json:"accepts" toml:"accepts"`
	RequiredTags []string `json:"required_tags,omitempty" toml:"required_tags"`
	Triggers     []string `json:"triggers" toml:"triggers"`
	Annotations  []string `json:"annotations,omitempty" toml:"annotations"`
	TimeoutMS    int64    `json:"timeout_ms,omitempty" toml:"timeout_ms"` // zero: 15s; maximum: 120000
}

// Enricher derives searchable text, optional tags and versioned preview
// annotations asynchronously after commit.
type Enricher interface {
	Plugin
	Enrich(context.Context, EnrichContext) error
}

// EnrichContext provides read-only access to the committed item and collects
// one bounded enrichment result.
type EnrichContext interface {
	Trigger() string
	Item() Item
	ActionSource
	SetResult(EnrichmentResult) error
}

// EnrichmentResult is the bounded derived output of one enricher invocation.
type EnrichmentResult struct {
	Status      string
	SearchDocs  []EnrichmentSearchDoc
	AddTags     []string
	Annotations []EnrichmentAnnotation
}

// EnrichmentSearchDoc contributes derived UTF-8 text to history search.
type EnrichmentSearchDoc struct {
	Kind string
	Text string
}

// EnrichmentAnnotation holds one versioned JSON payload and optional bounded assets.
type EnrichmentAnnotation struct {
	Type        string
	PayloadJSON []byte
	Assets      []EnrichmentAsset
}

// EnrichmentAsset is one bounded binary attachment referenced by an annotation.
type EnrichmentAsset struct {
	Key  string
	MIME string
	Data []byte
}

// LinkPreviewV1 is the canonical JSON payload for annotation type "link_preview.v1".
type LinkPreviewV1 struct {
	CanonicalURL string `json:"canonical_url,omitempty"`
	SiteName     string `json:"site_name,omitempty"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
	FaviconAsset string `json:"favicon_asset,omitempty"`
	ImageAsset   string `json:"image_asset,omitempty"`
}

type Origin struct {
	Kind     string // local_system, remote_device, explicit, action or external
	DeviceID string
	PluginID string
}

type File struct {
	Name string
	Size int64
}

// Item is a read-only description of the content being processed.
type Item struct {
	SourceApplication *sourceapp.Application
	ID                string
	Type              string // text, image, files, directory or directory_reference
	Text              string // empty unless the item has a text representation
	Formats           []string
	Files             []File
	Origin            Origin
}

// Policy is what will happen to the item after processing.
type Policy struct {
	Persist     bool
	Sync        bool
	Tags        []string
	ExpireAfter time.Duration // zero: never
}

// ProcessContext shows the item and policy so far and stages changes to the
// policy. A failed call, or an error returned from Process, drops them all.
type ProcessContext interface {
	Event() string
	Item() Item
	Policy() Policy
	AddTag(string) error
	RemoveTag(string) error
	SetPersist(bool) error
	SetSync(bool) error
	SetExpire(time.Duration) error
}

// ActionContext gives an action its source item and takes its one result.
type ActionContext interface {
	Action() string // the ActionSpec.ID being run
	Item() Item
	// SetText supplies a commit_text result. Call it exactly once.
	SetText(string) error
	// Open supplies an open host intent (URI, safe item file, or reveal). Call it exactly once.
	Open(OpenTarget) error
}

// ActionPart describes source bytes without exposing a host path.
type ActionPart struct {
	MIME string `json:"mime"`
	File bool   `json:"file"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ActionSource is available to Go Actors for the active invocation only.
// Open each part at most once and close the reader. At most four may be open.
// Readers are revoked when the Action ends or its context is cancelled.
type ActionSource interface {
	Parts() []ActionPart
	OpenPart(context.Context, int) (io.ReadCloser, error)
}

// SyncState is how a target fares during one send.
type SyncState string

const (
	SyncQueued     SyncState = "queued"
	SyncSending    SyncState = "sending"
	SyncSent       SyncState = "sent"
	SyncSuperseded SyncState = "superseded" // replaced by newer content before it went out
	SyncFailed     SyncState = "failed"
)

// SyncPart is one part of the content to send.
type SyncPart struct {
	MIME string
	File bool   // a file part; Name is its display name
	Name string // files only
	Size int64
	// Open reads the part. Representations are small; files may be large and
	// can fail with a changed-source error.
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// SyncView is the content one backend is asked to send, already filtered by
// that backend's policy.
type SyncView struct {
	SourceApplication *sourceapp.Application
	ID                string // transfer identity, shared by all backends of a commit
	TimestampMs       int64
	Parts             []SyncPart
	// Targets are the enabled channel IDs of an external-channel backend; nil
	// for other backends.
	Targets []string
}

// SyncHost reports the fate of a send. Targets are devices for peer_sessions
// backends and repositories for object_store ones; IDs are opaque and public.
type SyncHost interface {
	// Register announces the targets about to receive work, before any of them
	// starts.
	Register(targets []string) error
	// Report tells how a registered target fares. cause is never shown to the
	// user verbatim.
	Report(target string, state SyncState, cause error)
}

// SyncBackend is implemented by plugins that declare CapSyncBackend. Submit
// queues the view for the backend's targets without waiting for the network;
// queued=false with a nil error means there was nobody to send to.
type SyncBackend interface {
	Plugin
	Submit(ctx context.Context, v SyncView, h SyncHost) (queued bool, err error)
}

// ChannelPairer joins a provider group using a code. An empty code resumes
// the provider's persisted pairing. The context identifies the group privately.
type ChannelPairer interface {
	PairChannel(ctx context.Context, code string) (remoteContext []byte, reportedName string, err error)
}

// ChannelResolver is an optional extension of Receiver for external-channel
// backends. An empty result means the group has no active local channel.
type ChannelResolver interface {
	ResolveChannel(ctx context.Context, remoteContext []byte) (id string, err error)
}

// ChannelLeaver is implemented by external-channel backends that declare
// RemoteRevocation: LeaveChannel removes this device from the remote group.
// The engine deletes its own channel record only after it returns nil.
type ChannelLeaver interface {
	LeaveChannel(ctx context.Context, channelID string) error
}

// ReceivedPart is one in-memory representation of received content.
type ReceivedPart struct {
	MIME string
	Data []byte
}

// Received is content that arrived from a channel. Transfer is stable per
// remote message and View per exact content; together they let the engine
// drop the same message arriving twice, also through another backend.
type Received struct {
	SourceApplication *sourceapp.Application
	Transfer          string
	View              string
	Parts             []ReceivedPart
}

// Receiver takes content that arrived from an external channel. A non-nil
// error means the engine declined it (disabled channel, policy, no room); the
// backend drops the content and must not retry it.
type Receiver interface {
	Receive(ctx context.Context, channelID string, r Received) error
}

// ChannelAuthorizer lets an external-channel backend check current pull
// permission before returning a previously published representation.
type ChannelAuthorizer interface {
	AuthorizeChannel(context.Context, string, string) (bool, error)
}

// ReceiverAware is implemented by external-channel backends; the engine hands
// over the Receiver after Init and before Start.
type ReceiverAware interface {
	SetReceiver(Receiver)
}

// DirAware is implemented by in-process sync backends that keep state. The
// engine hands over the backend's private instance directory after Init and
// before Start; out-of-process backends are given theirs as the working
// directory instead.
type DirAware interface {
	SetDir(dir string)
}
