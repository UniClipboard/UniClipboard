// Package designspec compiles declarative desktop design specifications (TOML)
// into deterministic geometry, pixel-probe, and interaction-stability assertions
// executed against mygo/ui.Tester.
package designspec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// Hard meta-invariants that the declarative spec cannot relax without tripping
// SPEC_TAMPERED. This prevents automated agents from loosening tolerances to
// make failing UI tests pass.
const (
	MaxLegalViewportToleranceDIP = 1.0
	MaxLegalOverlapToleranceDIP  = 1.0
	MaxLegalHeightToleranceDIP   = 1.0
	MaxLegalColorToleranceRGB    = 12
	MinLegalGapDIP               = 0.0
	MinLegalHitTargetDIP         = 16.0
	MinLegalFastWindowMS         = 100
	MaxLegalNarrowViewportWidth  = 800
	MinLegalContrastRatio        = 3.0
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
	ViewportToleranceDIP      float32   `toml:"viewport_tolerance_dip"`
	ContainerToleranceDIP     float32   `toml:"container_tolerance_dip"`
	MinGapDIP                 float32   `toml:"min_gap_dip"`
	OverlapToleranceDIP       float32   `toml:"overlap_tolerance_dip"`
	MinHitWidthDIP            float32   `toml:"min_hit_width_dip"`
	MinHitHeightDIP           float32   `toml:"min_hit_height_dip"`
	ControlHeightRoles        []string  `toml:"control_height_roles"`
	AllowedControlHeightsDIP  []float32 `toml:"allowed_control_heights_dip"`
	ControlHeightToleranceDIP float32   `toml:"control_height_tolerance_dip"`
}

// PixelSpec defines global pixel-probe invariants.
type PixelSpec struct {
	TextBleedEnabled      bool     `toml:"text_bleed_enabled"`
	TextBleedInsetDIP     float32  `toml:"text_bleed_inset_dip"`
	TextBleedRGBThreshold int      `toml:"text_bleed_rgb_threshold"`
	TextBleedRoles        []string `toml:"text_bleed_roles"`
	ContrastEnabled       bool     `toml:"contrast_enabled"`
	MinContrastRatio      float64  `toml:"min_contrast_ratio"`
	ContrastRoles         []string `toml:"contrast_roles"`
}

// LawsFile is the top-level schema for laws.toml.
type LawsFile struct {
	Version    int          `toml:"version"`
	Matrix     MatrixSpec   `toml:"matrix"`
	FullMatrix MatrixSpec   `toml:"full_matrix"`
	Geometry   GeometrySpec `toml:"geometry"`
	Pixel      PixelSpec    `toml:"pixel"`
}

// InteractionSpec defines a fast-window / slow-window / resolved stability contract.
type InteractionSpec struct {
	ID                        string   `toml:"id"`
	Scene                     string   `toml:"scene"`
	Action                    string   `toml:"action"`
	FastWindowMS              int      `toml:"fast_window_ms"`
	ForbiddenTexts            []string `toml:"forbidden_texts"`
	ZeroBoundsShift           bool     `toml:"zero_bounds_shift"`
	DisabledUnchanged         bool     `toml:"disabled_unchanged"`
	ZeroPixelDiffOutside      bool     `toml:"zero_pixel_diff_outside"`
	SlowWindowZeroBoundsShift bool     `toml:"slow_window_zero_bounds_shift"`
	ResolvedImmediateState    bool     `toml:"resolved_immediate_state"`
	AllowRegions              []string `toml:"allow_regions"`
}

// InteractionsFile is the top-level schema for interactions.toml.
type InteractionsFile struct {
	Version      int               `toml:"version"`
	Interactions []InteractionSpec `toml:"interactions"`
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
	Rule         string   `toml:"rule"` // "align_center_y" | "horizontal_order" | "interior_color_matches_token"
	Targets      []string `toml:"targets"`
	Target       string   `toml:"target"`
	Token        string   `toml:"token"`
	ToleranceRGB int      `toml:"tolerance_rgb"`
	Left         string   `toml:"left"`
	Right        string   `toml:"right"`
	MinGapDIP    float32  `toml:"min_gap_dip"`
	ToleranceDIP float32  `toml:"tolerance_dip"`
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

// CompiledSpec is the validated, executable representation of the design spec.
type CompiledSpec struct {
	Laws               LawsFile
	Interactions       []InteractionSpec
	Scenes             []SceneSpec
	ControlHeightRoles map[ui.Role]bool
	TextBleedRoles     map[ui.Role]bool
	ContrastRoles      map[ui.Role]bool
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
	return Compile(laws, interactions, scenes)
}

// Compile validates raw spec structs against legal meta-invariants and returns
// a CompiledSpec ready for evaluation.
func Compile(laws LawsFile, interactions InteractionsFile, scenes ScenesFile) (*CompiledSpec, error) {
	if err := validateLaws(laws); err != nil {
		return nil, err
	}
	heightRoles, err := parseRoleSet("control_height_roles", laws.Geometry.ControlHeightRoles)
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
	if err := validateInteractions(interactions); err != nil {
		return nil, err
	}
	if err := validateScenes(scenes); err != nil {
		return nil, err
	}
	return &CompiledSpec{
		Laws:               laws,
		Interactions:       interactions.Interactions,
		Scenes:             scenes.Scenes,
		ControlHeightRoles: heightRoles,
		TextBleedRoles:     bleedRoles,
		ContrastRoles:      contrastRoles,
	}, nil
}

func parseRoleSet(field string, names []string) (map[ui.Role]bool, error) {
	out := make(map[ui.Role]bool, len(names))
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
	if len(g.ControlHeightRoles) > 0 {
		if len(g.AllowedControlHeightsDIP) == 0 {
			return errors.New("SPEC_TAMPERED: allowed_control_heights_dip must not be empty when control_height_roles is set")
		}
		if g.ControlHeightToleranceDIP < 0 || g.ControlHeightToleranceDIP > MaxLegalHeightToleranceDIP {
			return fmt.Errorf("SPEC_TAMPERED: control_height_tolerance_dip=%.2f outside legal range [0, %.2f]", g.ControlHeightToleranceDIP, MaxLegalHeightToleranceDIP)
		}
	}
	if laws.Pixel.ContrastEnabled && laws.Pixel.MinContrastRatio < MinLegalContrastRatio {
		return fmt.Errorf("SPEC_TAMPERED: min_contrast_ratio=%.2f below legal minimum %.2f", laws.Pixel.MinContrastRatio, MinLegalContrastRatio)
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
	for _, it := range f.Interactions {
		if it.ID == "" || it.Scene == "" || it.Action == "" {
			return fmt.Errorf("SPEC_TAMPERED: interaction missing id/scene/action: %+v", it)
		}
		if it.FastWindowMS < MinLegalFastWindowMS {
			return fmt.Errorf("SPEC_TAMPERED: interaction %s fast_window_ms=%d below legal minimum %d", it.ID, it.FastWindowMS, MinLegalFastWindowMS)
		}
		if !it.ZeroBoundsShift || !it.ZeroPixelDiffOutside {
			return fmt.Errorf("SPEC_TAMPERED: interaction %s must enforce zero_bounds_shift and zero_pixel_diff_outside", it.ID)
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
