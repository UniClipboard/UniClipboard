// Package designspec compiles declarative desktop design specifications (TOML)
// into deterministic geometry, pixel-probe, and interaction-stability assertions
// executed against mygo/ui.Tester.
package designspec

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/cue"
)

// Hard meta-invariants that the declarative spec cannot relax without tripping
// SPEC_TAMPERED. This prevents automated agents from loosening tolerances to
// make failing UI tests pass.
const (
	MaxLegalViewportToleranceDIP            = 1.0
	MaxLegalOverlapToleranceDIP             = 1.0
	MaxLegalHeightToleranceDIP              = 1.0
	MaxLegalColorToleranceRGB               = 12
	MinLegalGapDIP                          = 0.0
	MinLegalHitTargetDIP                    = 16.0
	MinLegalInputWidthDIP                   = 80.0
	MinLegalFastWindowMS                    = 100
	MaxLegalNarrowViewportWidth             = 800
	MinLegalContrastRatio                   = 3.0
	MaxLegalSingleLineInkRatio              = 0.78
	MaxLegalVerticalBleedInsetDIP           = 2.0
	MaxLegalIconFillRatio                   = 0.60
	MaxLegalIconSiblingRatio                = 1.35
	MaxLegalCueHeightToleranceDIP           = 0.5
	MaxLegalCueControlToleranceDIP          = 0.5
	MaxLegalCueAlignToleranceDIP            = 0.5
	MinLegalCueControlGapDIP                = 4.0
	MaxLegalCueColorToleranceRGB            = 2
	MaxLegalCueCornerOpaqueAlpha            = 199
	MaxLegalCueBottomShadowAlpha            = 4
	MinLegalCueTextContrastRatio            = 4.5
	MinLegalCueIconContrastRatio            = 3.0
	MaxLegalHoverLayoutShiftToleranceDIP    = 0.5
	MaxLegalHoverOverlayHaloDIP             = 32.0
	MaxLegalMediaChangedPixelRatio          = 0.05
	MaxLegalMediaRGBThreshold               = 24
	MinLegalMediaTransitionFrames           = 3
	MinLegalPrematureWrapLineGapDIP         = 12.0
	MaxLegalPrematureWrapSpareMarginDIP     = 24.0
	MaxLegalStateHeightShiftToleranceDIP    = 0.5
	MaxLegalStatePositionShiftToleranceDIP  = 0.5
	MaxLegalPopupOriginTeleportThresholdDIP = 24.0
)

// Viewport defines a target window size in DIPs.
type Viewport struct {
	Name   string `toml:"name"`
	Width  int    `toml:"width"`
	Height int    `toml:"height"`
}

// MatrixSpec defines the evaluation dimensions expanded by the compiler.
type MatrixSpec struct {
	Themes    []string   `toml:"themes"`
	Scales    []float32  `toml:"scales"`
	Locales   []string   `toml:"locales"`
	Viewports []Viewport `toml:"viewports"`
}

// GeometrySpec defines global geometric invariants.
type GeometrySpec struct {
	WorkspaceInsetDIP              float32   `toml:"workspace_inset_dip"`
	ViewportToleranceDIP           float32   `toml:"viewport_tolerance_dip"`
	ContainerToleranceDIP          float32   `toml:"container_tolerance_dip"`
	MinGapDIP                      float32   `toml:"min_gap_dip"`
	OverlapToleranceDIP            float32   `toml:"overlap_tolerance_dip"`
	MinHitWidthDIP                 float32   `toml:"min_hit_width_dip"`
	MinHitHeightDIP                float32   `toml:"min_hit_height_dip"`
	MinInputWidthDIP               float32   `toml:"min_input_width_dip"`
	MinInputWidthRoles             []string  `toml:"min_input_width_roles"`
	ControlHeightRoles             []string  `toml:"control_height_roles"`
	AllowedControlHeightsDIP       []float32 `toml:"allowed_control_heights_dip"`
	ControlHeightToleranceDIP      float32   `toml:"control_height_tolerance_dip"`
	PrematureWrapEnabled           bool      `toml:"premature_wrap_enabled"`
	PrematureWrapMaxLineGapDIP     float32   `toml:"premature_wrap_max_line_gap_dip"`
	PrematureWrapMinSpareMarginDIP float32   `toml:"premature_wrap_min_spare_margin_dip"`
}

// PixelSpec defines global pixel-probe invariants.
type PixelSpec struct {
	TextBleedEnabled       bool     `toml:"text_bleed_enabled"`
	TextBleedInsetDIP      float32  `toml:"text_bleed_inset_dip"`
	TextBleedRGBThreshold  int      `toml:"text_bleed_rgb_threshold"`
	TextBleedRoles         []string `toml:"text_bleed_roles"`
	VerticalBleedEnabled   bool     `toml:"vertical_bleed_enabled"`
	VerticalBleedInsetDIP  float32  `toml:"vertical_bleed_inset_dip"`
	MaxSingleLineHeightDIP float32  `toml:"max_single_line_height_dip"`
	MaxSingleLineInkRatio  float32  `toml:"max_single_line_ink_ratio"`
	ContrastEnabled        bool     `toml:"contrast_enabled"`
	MinContrastRatio       float64  `toml:"min_contrast_ratio"`
	ContrastRoles          []string `toml:"contrast_roles"`
	IconSizeEnabled        bool     `toml:"icon_size_enabled"`
	IconSizeContainerRoles []string `toml:"icon_size_container_roles"`
	IconSizeRGBThreshold   int      `toml:"icon_size_rgb_threshold"`
	MaxIconFillRatio       float32  `toml:"max_icon_fill_ratio"`
	MaxIconSiblingRatio    float32  `toml:"max_icon_sibling_ratio"`
}

// HoverSpec defines global hover layout-shift and unhover-restoration laws.
type HoverSpec struct {
	Enabled               bool    `toml:"enabled"`
	LayoutShiftTolDIP     float32 `toml:"layout_shift_tolerance_dip"`
	TargetHaloDIP         float32 `toml:"target_halo_dip"`
	OverlayShadowHaloDIP  float32 `toml:"overlay_shadow_halo_dip"`
	RequireUnhoverRestore bool    `toml:"require_unhover_restore"`
	MaxUnhoverDiffPixels  int     `toml:"max_unhover_diff_pixels"`
}

// StateStabilitySpec defines global state-transition zero-height-shift laws:
// conditional rows that are invisible in the normal state must never appear
// in-flow on a state change and grow container height or shift downstream UI.
type StateStabilitySpec struct {
	Enabled                    bool    `toml:"enabled"`
	HeightShiftTolDIP          float32 `toml:"height_shift_tolerance_dip"`
	PositionShiftTolDIP        float32 `toml:"position_shift_tolerance_dip"`
	ForbidConditionalRowGrowth bool    `toml:"forbid_conditional_row_growth"`
}

// PopupStabilitySpec defines global pointer-anchored popup / context-menu
// scroll-dismissal and origin-teleport prevention laws.
type PopupStabilitySpec struct {
	Enabled                    bool    `toml:"enabled"`
	DismissOnScroll            bool    `toml:"dismiss_on_scroll"`
	ForbidOriginTeleport       bool    `toml:"forbid_origin_teleport"`
	OriginTeleportThresholdDIP float32 `toml:"origin_teleport_threshold_dip"`
	MaxOutsideDiffPixels       int     `toml:"max_outside_diff_pixels"`
}

// LawsFile is the top-level schema for laws.toml.
type LawsFile struct {
	Version        int                `toml:"version"`
	Matrix         MatrixSpec         `toml:"matrix"`
	FullMatrix     MatrixSpec         `toml:"full_matrix"`
	Geometry       GeometrySpec       `toml:"geometry"`
	Pixel          PixelSpec          `toml:"pixel"`
	Hover          HoverSpec          `toml:"hover"`
	StateStability StateStabilitySpec `toml:"state_stability"`
	PopupStability PopupStabilitySpec `toml:"popup_stability"`
}

// InteractionSpec defines a fast-window / slow-window / resolved stability contract.
type InteractionSpec struct {
	ID                             string   `toml:"id"`
	Scene                          string   `toml:"scene"`
	Action                         string   `toml:"action"`
	FastWindowMS                   int      `toml:"fast_window_ms"`
	ForbiddenTexts                 []string `toml:"forbidden_texts"`
	ZeroBoundsShift                bool     `toml:"zero_bounds_shift"`
	DisabledUnchanged              bool     `toml:"disabled_unchanged"`
	ZeroPixelDiffOutside           bool     `toml:"zero_pixel_diff_outside"`
	SlowWindowZeroBoundsShift      bool     `toml:"slow_window_zero_bounds_shift"`
	SlowWindowDisabledUnchanged    bool     `toml:"slow_window_disabled_unchanged"`
	SlowWindowZeroPixelDiffOutside bool     `toml:"slow_window_zero_pixel_diff_outside"`
	ResolvedImmediateState         bool     `toml:"resolved_immediate_state"`
	ResolvedZeroPixelDiffOutside   bool     `toml:"resolved_zero_pixel_diff_outside"`
	AllowRegions                   []string `toml:"allow_regions"`
}

// HoverInteractionSpec defines a pointer-hover layout-shift and pixel-isolation contract.
type HoverInteractionSpec struct {
	ID                    string   `toml:"id"`
	Scene                 string   `toml:"scene"`
	Action                string   `toml:"action"`
	ZeroBoundsShift       bool     `toml:"zero_bounds_shift"`
	ZeroPixelDiffOutside  bool     `toml:"zero_pixel_diff_outside"`
	RequireUnhoverRestore bool     `toml:"require_unhover_restore"`
	RequireHoverOverlay   bool     `toml:"require_hover_overlay"`
	OverlayRole           string   `toml:"overlay_role"`
	AllowRegions          []string `toml:"allow_regions"`
}

// SelectionMediaInteractionSpec declares a pixel-level media continuity contract
// across selection switches so already-loaded image thumbnails never drop to
// blank or shimmer placeholders during tier upgrades/downgrades.
type SelectionMediaInteractionSpec struct {
	ID                      string  `toml:"id"`
	Scene                   string  `toml:"scene"`
	Action                  string  `toml:"action"`
	MaxChangedPixelRatio    float64 `toml:"max_changed_pixel_ratio"`
	RGBThreshold            int     `toml:"rgb_threshold"`
	MinTransitionFrames     int     `toml:"min_transition_frames"`
	RequirePreviousAndNext  bool    `toml:"require_previous_and_next"`
	RequireNonBlankBaseline bool    `toml:"require_non_blank_baseline"`
}

// StateInteractionSpec declares a state-transition height/layout stability
// contract forbidding normally-invisible conditional rows from growing row or
// container height and pushing downstream UI down.
type StateInteractionSpec struct {
	ID                         string `toml:"id"`
	Scene                      string `toml:"scene"`
	Action                     string `toml:"action"`
	ZeroHeightShift            bool   `toml:"zero_height_shift"`
	ZeroDownstreamShift        bool   `toml:"zero_downstream_shift"`
	ForbidConditionalHeightRow bool   `toml:"forbid_conditional_height_row"`
}

// PopupInteractionSpec declares how an anchored popup must dismiss.
type PopupInteractionSpec struct {
	ID                   string `toml:"id"`
	Scene                string `toml:"scene"`
	Action               string `toml:"action"`
	PopupRole            string `toml:"popup_role"`
	DismissOnReclick     bool   `toml:"dismiss_on_reclick"`
	DismissOnScroll      bool   `toml:"dismiss_on_scroll"`
	ForbidOriginTeleport bool   `toml:"forbid_origin_teleport"`
	ZeroPixelDiffOutside bool   `toml:"zero_pixel_diff_outside"`
	TestRebuildStability bool   `toml:"test_rebuild_stability"`
}

// InteractionsFile is the top-level schema for interactions.toml.
type InteractionsFile struct {
	Version                    int                             `toml:"version"`
	Interactions               []InteractionSpec               `toml:"interactions"`
	HoverInteractions          []HoverInteractionSpec          `toml:"hover_interactions"`
	SelectionMediaInteractions []SelectionMediaInteractionSpec `toml:"selection_media_interactions"`
	StateInteractions          []StateInteractionSpec          `toml:"state_interactions"`
	PopupInteractions          []PopupInteractionSpec          `toml:"popup_interactions"`
}

// AnchorSpec identifies a required semantic control within a scene.
type AnchorSpec struct {
	ID      string `toml:"id"`
	Role    string `toml:"role"`
	NameKey string `toml:"name_key"`
}

// ConstraintSpec defines a relative topological or token-color constraint between scene anchors.
type ConstraintSpec struct {
	ID           string   `toml:"id"`
	Rule         string   `toml:"rule"` // "align_center_y" | "horizontal_order" | "interior_color_matches_token" | "no_label_truncation" | "no_text_bleed" | "rounded_corners"
	Targets      []string `toml:"targets"`
	Target       string   `toml:"target"`
	Token        string   `toml:"token"`
	ToleranceRGB int      `toml:"tolerance_rgb"`
	Left         string   `toml:"left"`
	Right        string   `toml:"right"`
	MinGapDIP    float32  `toml:"min_gap_dip"`
	ToleranceDIP float32  `toml:"tolerance_dip"`
	Keycap       string   `toml:"keycap"`
	FontSizeDIP  float32  `toml:"font_size_dip"`
	FontWeight   int      `toml:"font_weight"`
	PaddingXDIP  float32  `toml:"padding_x_dip"`
	GapDIP       float32  `toml:"gap_dip"`
}

// SceneSpec defines a registered scene and its structural contract.
type SceneSpec struct {
	ID                     string           `toml:"id"`
	VerticalScroll         bool             `toml:"vertical_scroll"`
	CustomViewport         *Viewport        `toml:"custom_viewport"`
	MinHitHeightDIP        float32          `toml:"min_hit_height_dip"`
	MinInteractiveControls int              `toml:"min_interactive_controls"`
	Anchors                []AnchorSpec     `toml:"anchors"`
	Constraints            []ConstraintSpec `toml:"constraints"`
}

// ScenesFile is the top-level schema for scenes.toml.
type ScenesFile struct {
	Version int         `toml:"version"`
	Scenes  []SceneSpec `toml:"scenes"`
}

// CueCapsuleProfile defines the shared 44 DIP floating pill token and geometry
// contract enforced across all registered Cue surfaces.
type CueCapsuleProfile struct {
	PillHeightDIP           float32 `toml:"pill_height_dip"`
	PillHeightToleranceDIP  float32 `toml:"pill_height_tolerance_dip"`
	PillMinWidthDIP         float32 `toml:"pill_min_width_dip"`
	PillMaxWidthDIP         float32 `toml:"pill_max_width_dip"`
	PrimaryButtonHeightDIP  float32 `toml:"primary_button_height_dip"`
	CircularButtonSizeDIP   float32 `toml:"circular_button_size_dip"`
	ControlSizeToleranceDIP float32 `toml:"control_size_tolerance_dip"`
	DividerWidthDIP         float32 `toml:"divider_width_dip"`
	DividerHeightDIP        float32 `toml:"divider_height_dip"`
	AlignCenterYTolerance   float32 `toml:"align_center_y_tolerance_dip"`
	MinControlGapDIP        float32 `toml:"min_control_gap_dip"`
	InteriorColorTolRGB     int     `toml:"interior_color_tolerance_rgb"`
	LightBackdropHex        string  `toml:"light_backdrop_hex"`
	DarkBackdropHex         string  `toml:"dark_backdrop_hex"`
	CornerMaxOpaqueAlpha    uint8   `toml:"corner_max_opaque_alpha"`
	BottomShadowTailMaxA    uint8   `toml:"bottom_shadow_tail_max_alpha"`
	TextContrastMin         float64 `toml:"text_contrast_min"`
	IconContrastMin         float64 `toml:"icon_contrast_min"`
}

// CueControlSpec declares a required interactive control inside a Cue pill.
type CueControlSpec struct {
	ID            string `toml:"id"`
	Role          string `toml:"role"`
	Kind          string `toml:"kind"` // "primary_pill" | "ghost_pill" | "circular_30"
	NameKey       string `toml:"name_key"`
	ColorToken    string `toml:"color_token"`
	DividerBefore bool   `toml:"divider_before"`
	Disabled      bool   `toml:"disabled"`
}

// CueSceneSpec registers a Cue state in the unified pixel-alignment gate.
type CueSceneSpec struct {
	ID                     string           `toml:"id"`
	Family                 string           `toml:"family"`
	ToolbarNameKey         string           `toml:"toolbar_name_key"`
	ExpectedWidthDIP       float32          `toml:"expected_width_dip"`
	PillColorToken         string           `toml:"pill_color_token"`
	SkipControlAlignY      bool             `toml:"skip_control_align_y"`
	MinInteractiveControls int              `toml:"min_interactive_controls"`
	Controls               []CueControlSpec `toml:"controls"`
}

// CueTransitionSpec declares a zero-pixel-diff-outside dynamic state transition.
type CueTransitionSpec struct {
	ID                   string   `toml:"id"`
	Scene                string   `toml:"scene"`
	Action               string   `toml:"action"`
	AllowRegions         []string `toml:"allow_regions"`
	ZeroBoundsShift      bool     `toml:"zero_bounds_shift"`
	ZeroPixelDiffOutside bool     `toml:"zero_pixel_diff_outside"`
}

// CueMorphSpec declares geometric continuity checks across Receive->Action morph keyframes.
type CueMorphSpec struct {
	ID                     string    `toml:"id"`
	Scene                  string    `toml:"scene"`
	ToolbarNameKey         string    `toml:"toolbar_name_key"`
	DismissNameKey         string    `toml:"dismiss_name_key"`
	Keyframes              []float32 `toml:"keyframes"`
	DismissRightInsetDIP   float32   `toml:"dismiss_right_inset_dip"`
	DismissRightInsetTolDP float32   `toml:"dismiss_right_inset_tolerance_dip"`
}

// CuesFile is the top-level schema for cues.toml.
type CuesFile struct {
	Version        int                 `toml:"version"`
	CapsuleProfile CueCapsuleProfile   `toml:"capsule_profile"`
	Cues           []CueSceneSpec      `toml:"cues"`
	Transitions    []CueTransitionSpec `toml:"transitions"`
	Morphs         []CueMorphSpec      `toml:"morphs"`
}

// CompiledSpec is the validated, executable representation of the design spec.
type CompiledSpec struct {
	Laws                       LawsFile
	Interactions               []InteractionSpec
	HoverInteractions          []HoverInteractionSpec
	SelectionMediaInteractions []SelectionMediaInteractionSpec
	StateInteractions          []StateInteractionSpec
	PopupInteractions          []PopupInteractionSpec
	Scenes                     []SceneSpec
	CueProfile                 CueCapsuleProfile
	CueScenes                  []CueSceneSpec
	CueTransitions             []CueTransitionSpec
	CueMorphs                  []CueMorphSpec
	LightCueBackdrop           style.Color
	DarkCueBackdrop            style.Color
	ControlHeightRoles         map[ui.AccessRole]bool
	MinInputWidthRoles         map[ui.AccessRole]bool
	TextBleedRoles             map[ui.AccessRole]bool
	ContrastRoles              map[ui.AccessRole]bool
	IconSizeContainerRoles     map[ui.AccessRole]bool
}

// LoadDir loads, parses, compiles, and validates all declarative specs in dir.
func LoadDir(dir string) (*CompiledSpec, error) {
	var laws LawsFile
	if err := decodeStrictTOML(filepath.Join(dir, "laws.toml"), &laws); err != nil {
		return nil, fmt.Errorf("load laws.toml: %w", err)
	}
	var interactions InteractionsFile
	if err := decodeStrictTOML(filepath.Join(dir, "interactions.toml"), &interactions); err != nil {
		return nil, fmt.Errorf("load interactions.toml: %w", err)
	}
	var scenes ScenesFile
	if err := decodeStrictTOML(filepath.Join(dir, "scenes.toml"), &scenes); err != nil {
		return nil, fmt.Errorf("load scenes.toml: %w", err)
	}
	var cues CuesFile
	if err := decodeStrictTOML(filepath.Join(dir, "cues.toml"), &cues); err != nil {
		return nil, fmt.Errorf("load cues.toml: %w", err)
	}
	return CompileWithCues(laws, interactions, scenes, &cues)
}

// Compile validates raw spec structs against legal meta-invariants and returns
// a CompiledSpec ready for evaluation.
func Compile(laws LawsFile, interactions InteractionsFile, scenes ScenesFile) (*CompiledSpec, error) {
	return CompileWithCues(laws, interactions, scenes, nil)
}

// CompileWithCues validates raw spec structs including the optional cues.toml
// contract against legal meta-invariants.
func CompileWithCues(laws LawsFile, interactions InteractionsFile, scenes ScenesFile, cues *CuesFile) (*CompiledSpec, error) {
	if err := validateLaws(laws); err != nil {
		return nil, err
	}
	heightRoles, err := parseRoleSet("control_height_roles", laws.Geometry.ControlHeightRoles)
	if err != nil {
		return nil, err
	}
	inputWidthRoles, err := parseRoleSet("min_input_width_roles", laws.Geometry.MinInputWidthRoles)
	if err != nil {
		return nil, err
	}
	bleedRoles, err := parseRoleSet("text_bleed_roles", laws.Pixel.TextBleedRoles)
	if err != nil {
		return nil, err
	}
	contrastRoles, err := parseRoleSet("contrast_roles", laws.Pixel.ContrastRoles)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"button", "popup_button", "tab", "menu_button", "toggle_button", "menu_item", "menu_item_checkbox", "menu_item_radio", "link", "disclosure", "combobox", "checkbox", "radio"} {
		if !laws.Pixel.ContrastEnabled || !contrastRoles[roleByName[name]] {
			return nil, fmt.Errorf("SPEC_TAMPERED: contrast required for %s", name)
		}
	}
	iconContainerRoles, err := parseRoleSet("icon_size_container_roles", laws.Pixel.IconSizeContainerRoles)
	if err != nil {
		return nil, err
	}
	if err := validateInteractions(interactions); err != nil {
		return nil, err
	}
	if err := validateScenes(scenes); err != nil {
		return nil, err
	}
	compiled := &CompiledSpec{
		Laws:                       laws,
		Interactions:               interactions.Interactions,
		HoverInteractions:          interactions.HoverInteractions,
		SelectionMediaInteractions: interactions.SelectionMediaInteractions,
		StateInteractions:          interactions.StateInteractions,
		PopupInteractions:          interactions.PopupInteractions,
		Scenes:                     scenes.Scenes,
		ControlHeightRoles:         heightRoles,
		MinInputWidthRoles:         inputWidthRoles,
		TextBleedRoles:             bleedRoles,
		ContrastRoles:              contrastRoles,
		IconSizeContainerRoles:     iconContainerRoles,
	}
	if cues != nil {
		lightBg, darkBg, err := validateCues(*cues)
		if err != nil {
			return nil, err
		}
		compiled.CueProfile = cues.CapsuleProfile
		compiled.CueScenes = cues.Cues
		compiled.CueTransitions = cues.Transitions
		compiled.CueMorphs = cues.Morphs
		compiled.LightCueBackdrop = lightBg
		compiled.DarkCueBackdrop = darkBg
	}
	return compiled, nil
}

func parseRoleSet(field string, names []string) (map[ui.AccessRole]bool, error) {
	out := make(map[ui.AccessRole]bool, len(names))
	for _, raw := range names {
		r, ok := ParseRole(raw)
		if !ok {
			return nil, fmt.Errorf("laws.toml: unknown %s entry %q", field, raw)
		}
		out[r] = true
	}
	return out, nil
}

// SceneByID returns the registered scene spec by ID.
func (c *CompiledSpec) SceneByID(id string) (SceneSpec, bool) {
	for _, s := range c.Scenes {
		if s.ID == id {
			return s, true
		}
	}
	return SceneSpec{}, false
}

func decodeStrictTOML(path string, target any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	md, err := toml.Decode(string(raw), target)
	if err != nil {
		return err
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return fmt.Errorf("unknown keys in %s: %v", filepath.Base(path), undecoded)
	}
	return nil
}

func validateLaws(laws LawsFile) error {
	if laws.Version != 1 {
		return fmt.Errorf("SPEC_TAMPERED: unsupported laws.toml version %d", laws.Version)
	}
	if err := validateMatrix(laws.Matrix); err != nil {
		return err
	}
	if len(laws.FullMatrix.Themes) > 0 {
		if err := validateFullMatrix(laws.FullMatrix); err != nil {
			return err
		}
	}
	g := laws.Geometry
	if g.WorkspaceInsetDIP != 24 {
		return errors.New("SPEC_TAMPERED: workspace requires fixed 24 DIP margins")
	}
	if g.ViewportToleranceDIP < 0 || g.ViewportToleranceDIP > MaxLegalViewportToleranceDIP {
		return fmt.Errorf("SPEC_TAMPERED: viewport_tolerance_dip=%.2f outside legal range [0, %.2f]", g.ViewportToleranceDIP, MaxLegalViewportToleranceDIP)
	}
	if g.ContainerToleranceDIP < 0 || g.ContainerToleranceDIP > MaxLegalViewportToleranceDIP {
		return fmt.Errorf("SPEC_TAMPERED: container_tolerance_dip=%.2f outside legal range [0, %.2f]", g.ContainerToleranceDIP, MaxLegalViewportToleranceDIP)
	}
	if g.OverlapToleranceDIP < 0 || g.OverlapToleranceDIP > MaxLegalOverlapToleranceDIP {
		return fmt.Errorf("SPEC_TAMPERED: overlap_tolerance_dip=%.2f outside legal range [0, %.2f]", g.OverlapToleranceDIP, MaxLegalOverlapToleranceDIP)
	}
	if g.MinGapDIP < MinLegalGapDIP {
		return fmt.Errorf("SPEC_TAMPERED: min_gap_dip=%.2f below legal minimum %.2f", g.MinGapDIP, MinLegalGapDIP)
	}
	if g.MinHitWidthDIP < MinLegalHitTargetDIP || g.MinHitHeightDIP < MinLegalHitTargetDIP {
		return fmt.Errorf("SPEC_TAMPERED: min_hit target (%.1fx%.1f) below legal minimum %.1f", g.MinHitWidthDIP, g.MinHitHeightDIP, MinLegalHitTargetDIP)
	}
	if err := validateInputWidthLaws(g); err != nil {
		return err
	}
	if len(g.ControlHeightRoles) > 0 {
		if len(g.AllowedControlHeightsDIP) == 0 {
			return errors.New("SPEC_TAMPERED: allowed_control_heights_dip must not be empty when control_height_roles is set")
		}
		if g.ControlHeightToleranceDIP < 0 || g.ControlHeightToleranceDIP > MaxLegalHeightToleranceDIP {
			return fmt.Errorf("SPEC_TAMPERED: control_height_tolerance_dip=%.2f outside legal range [0, %.2f]", g.ControlHeightToleranceDIP, MaxLegalHeightToleranceDIP)
		}
	}
	if !g.PrematureWrapEnabled {
		return errors.New("SPEC_TAMPERED: geometry.premature_wrap_enabled must be true")
	}
	if g.PrematureWrapMaxLineGapDIP < MinLegalPrematureWrapLineGapDIP {
		return fmt.Errorf("SPEC_TAMPERED: premature_wrap_max_line_gap_dip=%.2f below legal minimum %.2f", g.PrematureWrapMaxLineGapDIP, MinLegalPrematureWrapLineGapDIP)
	}
	if g.PrematureWrapMinSpareMarginDIP < 0 || g.PrematureWrapMinSpareMarginDIP > MaxLegalPrematureWrapSpareMarginDIP {
		return fmt.Errorf("SPEC_TAMPERED: premature_wrap_min_spare_margin_dip=%.2f outside legal range [0, %.2f]", g.PrematureWrapMinSpareMarginDIP, MaxLegalPrematureWrapSpareMarginDIP)
	}
	if laws.Pixel.ContrastEnabled && laws.Pixel.MinContrastRatio < MinLegalContrastRatio {
		return fmt.Errorf("SPEC_TAMPERED: min_contrast_ratio=%.2f below legal minimum %.2f", laws.Pixel.MinContrastRatio, MinLegalContrastRatio)
	}
	if laws.Pixel.VerticalBleedEnabled {
		if laws.Pixel.VerticalBleedInsetDIP < 0 || laws.Pixel.VerticalBleedInsetDIP > MaxLegalVerticalBleedInsetDIP {
			return fmt.Errorf("SPEC_TAMPERED: vertical_bleed_inset_dip=%.2f outside legal range [0, %.2f]", laws.Pixel.VerticalBleedInsetDIP, MaxLegalVerticalBleedInsetDIP)
		}
		if laws.Pixel.MaxSingleLineInkRatio <= 0 || laws.Pixel.MaxSingleLineInkRatio > MaxLegalSingleLineInkRatio {
			return fmt.Errorf("SPEC_TAMPERED: max_single_line_ink_ratio=%.2f outside legal range (0, %.2f]", laws.Pixel.MaxSingleLineInkRatio, MaxLegalSingleLineInkRatio)
		}
	}
	if laws.Pixel.IconSizeEnabled {
		if len(laws.Pixel.IconSizeContainerRoles) == 0 {
			return errors.New("SPEC_TAMPERED: icon_size_container_roles must not be empty when icon_size_enabled is true")
		}
		if laws.Pixel.MaxIconFillRatio <= 0 || laws.Pixel.MaxIconFillRatio > MaxLegalIconFillRatio {
			return fmt.Errorf("SPEC_TAMPERED: max_icon_fill_ratio=%.2f outside legal range (0, %.2f]", laws.Pixel.MaxIconFillRatio, MaxLegalIconFillRatio)
		}
		if laws.Pixel.MaxIconSiblingRatio < 1.0 || laws.Pixel.MaxIconSiblingRatio > MaxLegalIconSiblingRatio {
			return fmt.Errorf("SPEC_TAMPERED: max_icon_sibling_ratio=%.2f outside legal range [1.00, %.2f]", laws.Pixel.MaxIconSiblingRatio, MaxLegalIconSiblingRatio)
		}
	}
	if err := validateHoverLaws(laws.Hover); err != nil {
		return err
	}
	if err := validateStateStabilityLaws(laws.StateStability); err != nil {
		return err
	}
	return validatePopupStabilityLaws(laws.PopupStability)
}

func validateInputWidthLaws(g GeometrySpec) error {
	if g.MinInputWidthDIP < MinLegalInputWidthDIP {
		return fmt.Errorf("SPEC_TAMPERED: min_input_width_dip=%.1f below legal minimum %.1f", g.MinInputWidthDIP, MinLegalInputWidthDIP)
	}
	for _, req := range []string{"text_field", "search"} {
		if !slices.Contains(g.MinInputWidthRoles, req) {
			return fmt.Errorf("SPEC_TAMPERED: geometry.min_input_width_roles must include %q", req)
		}
	}
	return nil
}

func validatePopupStabilityLaws(p PopupStabilitySpec) error {
	if !p.Enabled {
		return errors.New("SPEC_TAMPERED: popup_stability.enabled must be true")
	}
	if !p.DismissOnScroll {
		return errors.New("SPEC_TAMPERED: popup_stability.dismiss_on_scroll must be true")
	}
	if !p.ForbidOriginTeleport {
		return errors.New("SPEC_TAMPERED: popup_stability.forbid_origin_teleport must be true")
	}
	if p.OriginTeleportThresholdDIP <= 0 || p.OriginTeleportThresholdDIP > MaxLegalPopupOriginTeleportThresholdDIP {
		return fmt.Errorf("SPEC_TAMPERED: popup_stability.origin_teleport_threshold_dip=%.2f outside legal range (0, %.2f]", p.OriginTeleportThresholdDIP, MaxLegalPopupOriginTeleportThresholdDIP)
	}
	if p.MaxOutsideDiffPixels != 0 {
		return fmt.Errorf("SPEC_TAMPERED: popup_stability.max_outside_diff_pixels=%d must be 0", p.MaxOutsideDiffPixels)
	}
	return nil
}

func validateStateStabilityLaws(st StateStabilitySpec) error {
	if !st.Enabled {
		return errors.New("SPEC_TAMPERED: state_stability.enabled must be true")
	}
	if !st.ForbidConditionalRowGrowth {
		return errors.New("SPEC_TAMPERED: state_stability.forbid_conditional_row_growth must be true")
	}
	if st.HeightShiftTolDIP < 0 || st.HeightShiftTolDIP > MaxLegalStateHeightShiftToleranceDIP {
		return fmt.Errorf("SPEC_TAMPERED: state_stability.height_shift_tolerance_dip=%.2f outside legal range [0, %.2f]", st.HeightShiftTolDIP, MaxLegalStateHeightShiftToleranceDIP)
	}
	if st.PositionShiftTolDIP < 0 || st.PositionShiftTolDIP > MaxLegalStatePositionShiftToleranceDIP {
		return fmt.Errorf("SPEC_TAMPERED: state_stability.position_shift_tolerance_dip=%.2f outside legal range [0, %.2f]", st.PositionShiftTolDIP, MaxLegalStatePositionShiftToleranceDIP)
	}
	return nil
}

func validateHoverLaws(h HoverSpec) error {
	if !h.Enabled {
		return errors.New("SPEC_TAMPERED: hover.enabled must be true")
	}
	if h.LayoutShiftTolDIP < 0 || h.LayoutShiftTolDIP > MaxLegalHoverLayoutShiftToleranceDIP {
		return fmt.Errorf("SPEC_TAMPERED: hover.layout_shift_tolerance_dip=%.2f outside legal range [0, %.2f]", h.LayoutShiftTolDIP, MaxLegalHoverLayoutShiftToleranceDIP)
	}
	if h.TargetHaloDIP < 0 || h.TargetHaloDIP > MaxLegalHoverOverlayHaloDIP {
		return fmt.Errorf("SPEC_TAMPERED: hover.target_halo_dip=%.2f outside legal range [0, %.2f]", h.TargetHaloDIP, MaxLegalHoverOverlayHaloDIP)
	}
	if h.OverlayShadowHaloDIP < 0 || h.OverlayShadowHaloDIP > MaxLegalHoverOverlayHaloDIP {
		return fmt.Errorf("SPEC_TAMPERED: hover.overlay_shadow_halo_dip=%.2f outside legal range [0, %.2f]", h.OverlayShadowHaloDIP, MaxLegalHoverOverlayHaloDIP)
	}
	if !h.RequireUnhoverRestore {
		return errors.New("SPEC_TAMPERED: hover.require_unhover_restore must be true")
	}
	if h.MaxUnhoverDiffPixels != 0 {
		return fmt.Errorf("SPEC_TAMPERED: hover.max_unhover_diff_pixels=%d must be 0", h.MaxUnhoverDiffPixels)
	}
	return nil
}

func validateMatrix(m MatrixSpec) error {
	if !slices.Contains(m.Themes, "light") || !slices.Contains(m.Themes, "dark") {
		return errors.New("SPEC_TAMPERED: matrix.themes must include both light and dark")
	}
	if len(m.Scales) == 0 {
		return errors.New("SPEC_TAMPERED: matrix.scales must not be empty")
	}
	if !slices.Contains(m.Locales, "ru") && !slices.Contains(m.Locales, "pt-BR") {
		return errors.New("SPEC_TAMPERED: matrix.locales must include at least one expanded locale (ru or pt-BR)")
	}
	hasNarrow := false
	for _, vp := range m.Viewports {
		if vp.Width <= 0 || vp.Height <= 0 {
			return fmt.Errorf("SPEC_TAMPERED: invalid viewport %q (%dx%d)", vp.Name, vp.Width, vp.Height)
		}
		if vp.Width <= MaxLegalNarrowViewportWidth {
			hasNarrow = true
		}
	}
	if !hasNarrow {
		return fmt.Errorf("SPEC_TAMPERED: matrix.viewports must include a narrow viewport (width <= %d)", MaxLegalNarrowViewportWidth)
	}
	return nil
}

func validateFullMatrix(m MatrixSpec) error {
	if err := validateMatrix(m); err != nil {
		return err
	}
	if !slices.Contains(m.Scales, float32(2)) {
		return errors.New("SPEC_TAMPERED: full_matrix.scales must include 2x HiDPI")
	}
	for _, required := range []string{"zh-CN", "en", "ja", "pt-BR", "ru"} {
		if !slices.Contains(m.Locales, required) {
			return fmt.Errorf("SPEC_TAMPERED: full_matrix.locales missing required locale %q", required)
		}
	}
	return nil
}

func validateInteractions(f InteractionsFile) error {
	if f.Version != 1 {
		return fmt.Errorf("SPEC_TAMPERED: unsupported interactions.toml version %d", f.Version)
	}
	if len(f.Interactions) == 0 {
		return errors.New("SPEC_TAMPERED: interactions.toml must define at least one stability contract")
	}
	hasLocalizedIsolation := false
	hasHistoryLayout := false
	for _, it := range f.Interactions {
		if it.Action == "history_layout_switch" && it.Scene == "history" &&
			len(it.AllowRegions) == 1 && it.AllowRegions[0] == "toolbar" {
			hasHistoryLayout = true
		}
		if it.ID == "" || it.Scene == "" || it.Action == "" {
			return fmt.Errorf("SPEC_TAMPERED: interaction missing id/scene/action: %+v", it)
		}
		if it.FastWindowMS < MinLegalFastWindowMS {
			return fmt.Errorf("SPEC_TAMPERED: interaction %s fast_window_ms=%d below legal minimum %d", it.ID, it.FastWindowMS, MinLegalFastWindowMS)
		}
		if !it.ZeroBoundsShift || !it.ZeroPixelDiffOutside {
			return fmt.Errorf("SPEC_TAMPERED: interaction %s must enforce zero_bounds_shift and zero_pixel_diff_outside", it.ID)
		}
		if it.SlowWindowZeroPixelDiffOutside && (!it.SlowWindowDisabledUnchanged || !it.SlowWindowZeroBoundsShift) {
			return fmt.Errorf("SPEC_TAMPERED: interaction %s with slow_window_zero_pixel_diff_outside must also enforce slow_window_disabled_unchanged and slow_window_zero_bounds_shift", it.ID)
		}
		if it.SlowWindowDisabledUnchanged && it.SlowWindowZeroPixelDiffOutside && it.ResolvedZeroPixelDiffOutside {
			hasLocalizedIsolation = true
		}
	}
	if !hasHistoryLayout {
		return errors.New("SPEC_TAMPERED: history_layout_switch must isolate animation to the toolbar")
	}
	if !hasLocalizedIsolation {
		return errors.New("SPEC_TAMPERED: interactions.toml must define at least one localized isolation contract (slow_window_disabled_unchanged + slow_window_zero_pixel_diff_outside + resolved_zero_pixel_diff_outside)")
	}
	if err := validateHoverInteractions(f.HoverInteractions); err != nil {
		return err
	}
	if err := validateSelectionMediaInteractions(f.SelectionMediaInteractions); err != nil {
		return err
	}
	if err := validateStateInteractions(f.StateInteractions); err != nil {
		return err
	}
	return validatePopupInteractions(f.PopupInteractions)
}

func validatePopupInteractions(items []PopupInteractionSpec) error {
	selectScenes := map[string]string{
		"SPEC-STAB-SELECT-RECLICK":          "settings:shortcuts",
		"SPEC-STAB-LANGUAGE-SELECT-RECLICK": "settings",
	}
	hasScroll := false
	for _, p := range items {
		if p.ID == "" || p.Scene == "" || p.Action == "" {
			return fmt.Errorf("SPEC_TAMPERED: popup interaction missing id/scene/action: %+v", p)
		}
		if p.Action == "select_reclick" {
			if selectScenes[p.ID] != p.Scene || p.PopupRole != "listbox" || !p.DismissOnReclick {
				return fmt.Errorf("SPEC_TAMPERED: invalid select re-click contract %s for %s", p.ID, p.Scene)
			}
			delete(selectScenes, p.ID)
			continue
		}
		hasScroll = true
		role, ok := ParseRole(p.PopupRole)
		if !ok || !IsOverlayContainer(role) {
			return fmt.Errorf("SPEC_TAMPERED: popup interaction %s has invalid popup_role %q", p.ID, p.PopupRole)
		}
		if !p.DismissOnScroll || !p.ForbidOriginTeleport || !p.ZeroPixelDiffOutside {
			return fmt.Errorf("SPEC_TAMPERED: popup interaction %s must enforce dismiss_on_scroll, forbid_origin_teleport, and zero_pixel_diff_outside", p.ID)
		}
		if !p.TestRebuildStability {
			return fmt.Errorf("SPEC_TAMPERED: popup interaction %s must enforce test_rebuild_stability", p.ID)
		}
	}
	if !hasScroll || len(selectScenes) != 0 {
		return errors.New("SPEC_TAMPERED: missing scroll or select re-click stability contract")
	}
	return nil
}

func validateStateInteractions(items []StateInteractionSpec) error {
	if !slices.ContainsFunc(items, func(st StateInteractionSpec) bool {
		return st.Action == "quick_panel_merge_separator" && st.Scene == "quick-panel:multi-satellite" && st.ID == "SPEC-STAB-QP-MERGE-SEPARATOR"
	}) {
		return errors.New("SPEC_TAMPERED: missing Quick Panel merge separator stability contract")
	}
	for _, st := range items {
		if st.ID == "" || st.Scene == "" || st.Action == "" {
			return fmt.Errorf("SPEC_TAMPERED: state interaction missing id/scene/action: %+v", st)
		}
		if !st.ZeroHeightShift || !st.ZeroDownstreamShift || !st.ForbidConditionalHeightRow {
			return fmt.Errorf("SPEC_TAMPERED: state interaction %s must enforce zero_height_shift, zero_downstream_shift, and forbid_conditional_height_row", st.ID)
		}
	}
	return nil
}

func validateSelectionMediaInteractions(items []SelectionMediaInteractionSpec) error {
	if len(items) == 0 {
		return errors.New("SPEC_TAMPERED: interactions.toml must define at least one selection_media_interactions stability contract")
	}
	for _, m := range items {
		if m.ID == "" || m.Scene == "" || m.Action == "" {
			return fmt.Errorf("SPEC_TAMPERED: selection media interaction missing id/scene/action: %+v", m)
		}
		if m.MaxChangedPixelRatio < 0 || m.MaxChangedPixelRatio > MaxLegalMediaChangedPixelRatio {
			return fmt.Errorf("SPEC_TAMPERED: selection media interaction %s max_changed_pixel_ratio=%.3f outside legal range [0, %.3f]", m.ID, m.MaxChangedPixelRatio, MaxLegalMediaChangedPixelRatio)
		}
		if m.RGBThreshold < 1 || m.RGBThreshold > MaxLegalMediaRGBThreshold {
			return fmt.Errorf("SPEC_TAMPERED: selection media interaction %s rgb_threshold=%d outside legal range [1, %d]", m.ID, m.RGBThreshold, MaxLegalMediaRGBThreshold)
		}
		if m.MinTransitionFrames < MinLegalMediaTransitionFrames {
			return fmt.Errorf("SPEC_TAMPERED: selection media interaction %s min_transition_frames=%d below legal minimum %d", m.ID, m.MinTransitionFrames, MinLegalMediaTransitionFrames)
		}
		if !m.RequirePreviousAndNext {
			return fmt.Errorf("SPEC_TAMPERED: selection media interaction %s must enforce require_previous_and_next", m.ID)
		}
		if !m.RequireNonBlankBaseline {
			return fmt.Errorf("SPEC_TAMPERED: selection media interaction %s must enforce require_non_blank_baseline", m.ID)
		}
	}
	return nil
}

func validateHoverInteractions(items []HoverInteractionSpec) error {
	if len(items) == 0 {
		return errors.New("SPEC_TAMPERED: interactions.toml must define at least one hover_interactions stability contract")
	}
	for _, h := range items {
		if h.ID == "" || h.Scene == "" || h.Action == "" {
			return fmt.Errorf("SPEC_TAMPERED: hover interaction missing id/scene/action: %+v", h)
		}
		if !h.ZeroBoundsShift || !h.ZeroPixelDiffOutside {
			return fmt.Errorf("SPEC_TAMPERED: hover interaction %s must enforce zero_bounds_shift and zero_pixel_diff_outside", h.ID)
		}
		if !h.RequireUnhoverRestore {
			return fmt.Errorf("SPEC_TAMPERED: hover interaction %s must enforce require_unhover_restore", h.ID)
		}
		if h.RequireHoverOverlay {
			role, ok := ParseRole(h.OverlayRole)
			if !ok || !IsOverlayContainer(role) {
				return fmt.Errorf("SPEC_TAMPERED: hover interaction %s has invalid overlay_role %q", h.ID, h.OverlayRole)
			}
		}
	}
	return nil
}

func validateScenes(f ScenesFile) error {
	if f.Version != 1 {
		return fmt.Errorf("SPEC_TAMPERED: unsupported scenes.toml version %d", f.Version)
	}
	if len(f.Scenes) == 0 {
		return errors.New("SPEC_TAMPERED: scenes.toml must register at least one scene")
	}
	if !slices.ContainsFunc(f.Scenes, func(sc SceneSpec) bool {
		return sc.ID == "settings:copyFeedback" && sc.CustomViewport == nil && sc.MinInteractiveControls >= 7 &&
			slices.Contains(sc.Anchors, AnchorSpec{ID: "files", Role: "toggle_button", NameKey: "文件"}) &&
			slices.Contains(sc.Anchors, AnchorSpec{ID: "sample", Role: "button", NameKey: "体验效果"})
	}) {
		return errors.New("SPEC_TAMPERED: missing Copy Feedback selector or sample action")
	}
	if !slices.ContainsFunc(f.Scenes, func(sc SceneSpec) bool {
		if sc.ID != "audit:timeline" {
			return false
		}
		anchor := AnchorSpec{ID: "stage", Role: "region", NameKey: "① Receive · 远端接收"}
		return slices.Contains(sc.Anchors, anchor) && slices.ContainsFunc(sc.Constraints, func(c ConstraintSpec) bool {
			return c.ID == "SPEC-PIX-CORNER-OVERFLOW" && c.Rule == "rounded_corners" && c.Target == anchor.ID
		})
	}) {
		return errors.New("SPEC_TAMPERED: missing audit timeline corner check")
	}
	if !slices.ContainsFunc(f.Scenes, func(sc SceneSpec) bool {
		return sc.ID == "quick-panel:link-satellite" && sc.CustomViewport != nil && sc.CustomViewport.Width == 400 && sc.CustomViewport.Height == 480
	}) {
		return errors.New("SPEC_TAMPERED: missing Quick Panel link satellite at default width")
	}
	for id := range workspaceEdges {
		if !slices.ContainsFunc(f.Scenes, func(sc SceneSpec) bool { return sc.ID == id && sc.CustomViewport == nil }) {
			return fmt.Errorf("SPEC_TAMPERED: missing full workspace scene %s", id)
		}
	}
	for _, sc := range f.Scenes {
		if sc.ID == "" {
			return errors.New("SPEC_TAMPERED: scene missing id")
		}
		if sc.MinHitHeightDIP > 0 && sc.MinHitHeightDIP < MinLegalHitTargetDIP {
			return fmt.Errorf("SPEC_TAMPERED: scene %q min_hit_height_dip=%.1f below legal minimum %.1f", sc.ID, sc.MinHitHeightDIP, MinLegalHitTargetDIP)
		}
		for _, a := range sc.Anchors {
			if _, ok := ParseRole(a.Role); !ok {
				return fmt.Errorf("scenes.toml: scene %q anchor %q has unknown role %q", sc.ID, a.ID, a.Role)
			}
		}
		validTokens := boardui.ColorTokenNames()
		for _, c := range sc.Constraints {
			if c.Rule != "interior_color_matches_token" {
				continue
			}
			if !slices.Contains(validTokens, c.Token) {
				return fmt.Errorf("scenes.toml: constraint %q references unknown boardui token %q", c.ID, c.Token)
			}
			if c.ToleranceRGB < 0 || c.ToleranceRGB > MaxLegalColorToleranceRGB {
				return fmt.Errorf("SPEC_TAMPERED: constraint %q tolerance_rgb=%d outside legal range [0, %d]", c.ID, c.ToleranceRGB, MaxLegalColorToleranceRGB)
			}
		}
	}
	return nil
}

// CueSceneByID returns the registered Cue scene spec by ID.
func (c *CompiledSpec) CueSceneByID(id string) (CueSceneSpec, bool) {
	for _, s := range c.CueScenes {
		if s.ID == id {
			return s, true
		}
	}
	return CueSceneSpec{}, false
}

func validateCues(f CuesFile) (style.Color, style.Color, error) {
	if f.Version != 1 {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: unsupported cues.toml version %d", f.Version)
	}
	lightBg, darkBg, err := validateCueProfile(f.CapsuleProfile)
	if err != nil {
		return style.Color{}, style.Color{}, err
	}
	if len(f.Cues) == 0 {
		return style.Color{}, style.Color{}, errors.New("SPEC_TAMPERED: cues.toml must register at least one cue scene")
	}
	validTokens := cue.ColorTokenNames()
	seenIDs := make(map[string]bool, len(f.Cues))
	for _, sc := range f.Cues {
		if err := validateCueScene(sc, validTokens, seenIDs); err != nil {
			return style.Color{}, style.Color{}, err
		}
	}
	for _, tr := range f.Transitions {
		if tr.ID == "" || tr.Scene == "" || tr.Action == "" {
			return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: cue transition missing id/scene/action: %+v", tr)
		}
		if !tr.ZeroBoundsShift || !tr.ZeroPixelDiffOutside {
			return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: cue transition %s must enforce zero_bounds_shift and zero_pixel_diff_outside", tr.ID)
		}
	}
	for _, m := range f.Morphs {
		if m.ID == "" || m.Scene == "" || m.ToolbarNameKey == "" || m.DismissNameKey == "" {
			return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: cue morph missing required metadata: %+v", m)
		}
		if len(m.Keyframes) < 3 {
			return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: cue morph %s must specify at least 3 keyframes", m.ID)
		}
	}
	return lightBg, darkBg, nil
}

func validateCueScene(sc CueSceneSpec, validTokens []string, seenIDs map[string]bool) error {
	if sc.ID == "" || sc.ToolbarNameKey == "" {
		return fmt.Errorf("SPEC_TAMPERED: cue scene missing id or toolbar_name_key: %+v", sc)
	}
	if seenIDs[sc.ID] {
		return fmt.Errorf("cues.toml: duplicate cue scene id %q", sc.ID)
	}
	seenIDs[sc.ID] = true
	if sc.PillColorToken != "" && !slices.Contains(validTokens, sc.PillColorToken) {
		return fmt.Errorf("cues.toml: cue %q references unknown cue token %q", sc.ID, sc.PillColorToken)
	}
	if sc.MinInteractiveControls < 1 {
		return fmt.Errorf("SPEC_TAMPERED: cue %q min_interactive_controls=%d must be >= 1", sc.ID, sc.MinInteractiveControls)
	}
	for _, ctrl := range sc.Controls {
		if err := validateCueControl(sc.ID, ctrl, validTokens); err != nil {
			return err
		}
	}
	return nil
}

func validateCueControl(sceneID string, ctrl CueControlSpec, validTokens []string) error {
	if ctrl.ID == "" || ctrl.NameKey == "" {
		return fmt.Errorf("cues.toml: cue %q control missing id or name_key: %+v", sceneID, ctrl)
	}
	if _, ok := ParseRole(ctrl.Role); !ok {
		return fmt.Errorf("cues.toml: cue %q control %q has unknown role %q", sceneID, ctrl.ID, ctrl.Role)
	}
	switch ctrl.Kind {
	case "primary_pill", "ghost_pill", "circular_30":
	default:
		return fmt.Errorf("cues.toml: cue %q control %q has unknown kind %q", sceneID, ctrl.ID, ctrl.Kind)
	}
	if ctrl.ColorToken != "" && !slices.Contains(validTokens, ctrl.ColorToken) {
		return fmt.Errorf("cues.toml: cue %q control %q references unknown cue token %q", sceneID, ctrl.ID, ctrl.ColorToken)
	}
	return nil
}

func validateCueProfile(p CueCapsuleProfile) (style.Color, style.Color, error) {
	if math.Abs(float64(p.PillHeightDIP-cue.PillHeight)) > 0.01 {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: capsule_profile.pill_height_dip=%.2f must equal cue.PillHeight (%d)", p.PillHeightDIP, cue.PillHeight)
	}
	if p.PillHeightToleranceDIP < 0 || p.PillHeightToleranceDIP > MaxLegalCueHeightToleranceDIP {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: pill_height_tolerance_dip=%.2f outside [0, %.2f]", p.PillHeightToleranceDIP, MaxLegalCueHeightToleranceDIP)
	}
	if p.PillMinWidthDIP <= 0 || p.PillMaxWidthDIP <= p.PillMinWidthDIP {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: invalid pill width bounds [%.1f, %.1f]", p.PillMinWidthDIP, p.PillMaxWidthDIP)
	}
	if math.Abs(float64(p.PrimaryButtonHeightDIP-cue.PrimaryButtonHeight)) > 0.01 {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: primary_button_height_dip=%.2f must equal cue.PrimaryButtonHeight (%d)", p.PrimaryButtonHeightDIP, cue.PrimaryButtonHeight)
	}
	if math.Abs(float64(p.CircularButtonSizeDIP-cue.CircularButtonSize)) > 0.01 {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: circular_button_size_dip=%.2f must equal cue.CircularButtonSize (%d)", p.CircularButtonSizeDIP, cue.CircularButtonSize)
	}
	if p.ControlSizeToleranceDIP < 0 || p.ControlSizeToleranceDIP > MaxLegalCueControlToleranceDIP {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: control_size_tolerance_dip=%.2f outside [0, %.2f]", p.ControlSizeToleranceDIP, MaxLegalCueControlToleranceDIP)
	}
	if math.Abs(float64(p.DividerHeightDIP-cue.DividerHeight)) > 0.01 || p.DividerWidthDIP <= 0 {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: divider size %.1fx%.1f must match 1x%d", p.DividerWidthDIP, p.DividerHeightDIP, cue.DividerHeight)
	}
	if p.AlignCenterYTolerance < 0 || p.AlignCenterYTolerance > MaxLegalCueAlignToleranceDIP {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: align_center_y_tolerance_dip=%.2f outside [0, %.2f]", p.AlignCenterYTolerance, MaxLegalCueAlignToleranceDIP)
	}
	if p.MinControlGapDIP < MinLegalCueControlGapDIP {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: min_control_gap_dip=%.2f below legal minimum %.2f", p.MinControlGapDIP, MinLegalCueControlGapDIP)
	}
	if p.InteriorColorTolRGB < 0 || p.InteriorColorTolRGB > MaxLegalCueColorToleranceRGB {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: interior_color_tolerance_rgb=%d outside [0, %d]", p.InteriorColorTolRGB, MaxLegalCueColorToleranceRGB)
	}
	if p.CornerMaxOpaqueAlpha > MaxLegalCueCornerOpaqueAlpha {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: corner_max_opaque_alpha=%d exceeds legal max %d", p.CornerMaxOpaqueAlpha, MaxLegalCueCornerOpaqueAlpha)
	}
	if p.BottomShadowTailMaxA > MaxLegalCueBottomShadowAlpha {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: bottom_shadow_tail_max_alpha=%d exceeds legal max %d", p.BottomShadowTailMaxA, MaxLegalCueBottomShadowAlpha)
	}
	if p.TextContrastMin < MinLegalCueTextContrastRatio {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: text_contrast_min=%.2f below legal minimum %.2f", p.TextContrastMin, MinLegalCueTextContrastRatio)
	}
	if p.IconContrastMin < MinLegalCueIconContrastRatio {
		return style.Color{}, style.Color{}, fmt.Errorf("SPEC_TAMPERED: icon_contrast_min=%.2f below legal minimum %.2f", p.IconContrastMin, MinLegalCueIconContrastRatio)
	}
	lightBg, err := parseHexColor(p.LightBackdropHex)
	if err != nil {
		return style.Color{}, style.Color{}, fmt.Errorf("cues.toml: invalid light_backdrop_hex %q: %w", p.LightBackdropHex, err)
	}
	darkBg, err := parseHexColor(p.DarkBackdropHex)
	if err != nil {
		return style.Color{}, style.Color{}, fmt.Errorf("cues.toml: invalid dark_backdrop_hex %q: %w", p.DarkBackdropHex, err)
	}
	return lightBg, darkBg, nil
}

func parseHexColor(s string) (style.Color, error) {
	hex := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(hex) != 6 {
		return style.Color{}, errors.New("expected 6-digit hex color")
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return style.Color{}, err
	}
	return style.RGB(uint8((v>>16)&0xff), uint8((v>>8)&0xff), uint8(v&0xff)), nil
}
