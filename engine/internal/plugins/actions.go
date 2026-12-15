package plugins

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

var (
	actionIDRe = regexp.MustCompile("^[a-z][a-z0-9_-]*$")

	validActionEffects = map[string]bool{
		plugin.ActionEffectCommitText: true,
		plugin.ActionEffectOpenURL:    true,
		plugin.ActionEffectNotify:     true,
		plugin.ActionEffectExportFile: true,
	}
	validActionInputs = map[string]bool{
		"text": true, "image": true, "files": true, "directory": true,
	}
	validActionPlacements = map[string]bool{
		plugin.ActionPlacementHistoryItemMenu:      true,
		plugin.ActionPlacementHistoryContextMenu:   true,
		plugin.ActionPlacementHistoryToolbar:       true,
		plugin.ActionPlacementHistoryActionBarMore: true,
		plugin.ActionPlacementQuickPanel:           true,
		plugin.ActionPlacementCue:                  true,
	}
	validCueOrigins = map[string]bool{
		"local_system": true, "remote_device": true, "explicit": true, "external": true,
	}
	validCommitPostActions = map[string]bool{
		plugin.ActionPostCopy: true, plugin.ActionPostNotify: true,
		plugin.ActionPostPresent: true, plugin.ActionPostSelect: true, plugin.ActionPostNone: true,
	}
	validNotifyOrNonePostActions = map[string]bool{
		plugin.ActionPostNotify: true, plugin.ActionPostNone: true,
	}
)

// Action owns its input slices and the pattern compiled during validation.
type Action struct {
	plugin.ActionSpec
	Pattern *regexp.Regexp
}

func hasControlRune(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func prepareActions(actions []plugin.ActionSpec) ([]Action, error) {
	if len(actions) == 0 {
		return nil, nil
	}
	out := make([]Action, len(actions))
	ids := map[string]bool{}
	for i, spec := range actions {
		a := &out[i]
		a.ActionSpec = spec
		a.Effect = plugin.EffectiveActionEffect(a.Effect)
		if err := firstRuleError([]struct {
			bad bool
			msg string
		}{
			{len(a.ID) > 64 || !actionIDRe.MatchString(a.ID) || ids[a.ID], "invalid or repeated action ID"},
			{a.Title == "" || len(a.Title) > 64 || !utf8.ValidString(a.Title) || hasControlRune(a.Title), "invalid action title"},
			{a.Icon != "" && !plugin.ValidActionIcon(a.Icon), "invalid action icon"},
			{!validActionEffects[a.Effect], "invalid action effect"},
			{a.TimeoutMS < 0 || a.TimeoutMS > 300000, "action timeout is outside 0..300000ms"},
			{len(a.Accepts) == 0 || len(a.Accepts) > 4, "invalid action input types"},
			{len(a.Placements) == 0 || len(a.Placements) > 6, "invalid action placements"},
		}); err != nil {
			return nil, err
		}
		if err := a.validateInputs(); err != nil {
			return nil, err
		}
		if err := validatePostActions(a.Effect, a.PostActions); err != nil {
			return nil, err
		}
		a.Accepts = slices.Clone(a.Accepts)
		a.Placements = slices.Clone(a.Placements)
		a.PostActions = slices.Clone(a.PostActions)
		if len(a.PostActions) == 0 {
			a.PostActions = []string{plugin.ActionPostNone}
		}
		ids[a.ID] = true
	}
	return out, nil
}

func checkUniqueSet(values []string, allowed map[string]bool, invalidMsg, repeatedMsg string) error {
	for i, v := range values {
		if !allowed[v] {
			return errors.New(invalidMsg)
		}
		if slices.Contains(values[:i], v) {
			return errors.New(repeatedMsg)
		}
	}
	return nil
}

func (a *Action) validateInputs() error {
	if !uniqueAllowed(a.Accepts, validActionInputs) {
		return errors.New("invalid or repeated action input type")
	}
	if err := checkUniqueSet(a.Placements, validActionPlacements, "invalid action placement", "repeated action placement"); err != nil {
		return err
	}
	hasCuePlacement := slices.Contains(a.Placements, plugin.ActionPlacementCue)
	if err := firstRuleError([]struct {
		bad bool
		msg string
	}{
		{hasCuePlacement && a.Cue == nil, "cue placement requires a cue block"},
		{!hasCuePlacement && a.Cue != nil, "cue block requires cue placement"},
	}); err != nil {
		return err
	}
	if a.Cue == nil {
		return nil
	}
	a.Cue = CloneCue(a.Cue)
	return a.validateCue()
}

func validatePostActions(effect string, posts []string) error {
	if effect == plugin.ActionEffectNotify {
		if len(posts) > 1 || (len(posts) == 1 && posts[0] != plugin.ActionPostNone) {
			return errors.New("notify action only supports none post action")
		}
		return nil
	}
	allowed, invalidMsg := validNotifyOrNonePostActions, effect+" action only supports none or notify post actions"
	if effect == plugin.ActionEffectCommitText {
		if len(posts) == 0 || len(posts) > 4 {
			return errors.New("invalid action post actions")
		}
		allowed, invalidMsg = validCommitPostActions, "invalid action post action"
	} else if len(posts) > 2 {
		return errors.New("invalid action post actions for " + effect)
	}
	if err := checkUniqueSet(posts, allowed, invalidMsg, "repeated action post action"); err != nil {
		return err
	}
	if len(posts) > 1 && slices.Contains(posts, plugin.ActionPostNone) {
		return errors.New("post action none cannot be combined with other post actions")
	}
	return nil
}

func (a *Action) validateCue() error {
	cs := a.Cue
	if err := firstRuleError([]struct {
		bad bool
		msg string
	}{
		{cs.Priority < -1000 || cs.Priority > 1000, "action cue priority must be within -1000..1000"},
		{len(cs.Origins) == 0 || len(cs.Origins) > 4, "action cue origins must be non-empty"},
	}); err != nil {
		return err
	}
	if err := checkUniqueSet(cs.Origins, validCueOrigins, "invalid action cue origin", "repeated action cue origin"); err != nil {
		return err
	}
	return a.validateCueMatch(cs.Match)
}

// CloneCue separates both registered declarations and SDK results from
// their callers, including nested conditions.
func CloneCue(in *plugin.ActionCueSpec) *plugin.ActionCueSpec {
	if in == nil {
		return nil
	}
	out := *in
	out.Origins = slices.Clone(in.Origins)
	if in.Match != nil {
		m := *in.Match
		m.RequiredTags = slices.Clone(m.RequiredTags)
		m.MIME = slices.Clone(m.MIME)
		out.Match = &m
	}
	return &out
}

func validCueMIMEs(patterns []string) bool {
	seen := make(map[string]bool, len(patterns))
	for _, mt := range patterns {
		norm := strings.ToLower(strings.TrimSpace(mt))
		if norm == "" || len(norm) > 128 || !utf8.ValidString(norm) || seen[norm] {
			return false
		}
		seen[norm] = true
	}
	return true
}

func (a *Action) validateCueMatch(m *plugin.ActionCueMatch) error {
	if m == nil {
		m = &plugin.ActionCueMatch{}
	}
	textOnlyNoPred := slices.Equal(a.Accepts, []string{"text"}) && len(m.RequiredTags) == 0 && m.Regex == "" && m.MinBytes == 0 && m.MaxBytes == 0
	badBounds := m.MinBytes < 0 || m.MaxBytes < 0 || (m.MinBytes > 0 && m.MaxBytes > 0 && m.MinBytes > m.MaxBytes)
	if err := firstRuleError([]struct {
		bad bool
		msg string
	}{
		{len(m.RequiredTags) > rpc.MaxTags, "too many action cue required tags"},
		{!validTags(m.RequiredTags), "invalid or repeated action cue required tag"},
		{badBounds, "invalid action cue byte bounds"},
		{len(m.MIME) > 16, "too many action cue mime patterns"},
		{!validCueMIMEs(m.MIME), "invalid or repeated action cue mime pattern"},
		{textOnlyNoPred, "text-only cue action must declare at least one match predicate (required_tags, regex, min_bytes, or max_bytes)"},
	}); err != nil {
		return err
	}
	if m.Regex == "" {
		return nil
	}
	if len(m.Regex) > plugin.MaxCueRegexBytes || !utf8.ValidString(m.Regex) {
		return errors.New("action cue regex exceeds limit or is not valid UTF-8")
	}
	pattern, err := regexp.Compile(m.Regex)
	if err != nil {
		return errors.New("invalid action cue regex")
	}
	a.Pattern = pattern
	return nil
}
