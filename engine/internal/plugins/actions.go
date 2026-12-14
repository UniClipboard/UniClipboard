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

var actionIDRe = regexp.MustCompile("^[a-z][a-z0-9_-]*$")

// Action owns its input slices and the pattern compiled during validation.
type Action struct {
	plugin.ActionSpec
	Pattern *regexp.Regexp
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
		switch {
		case len(a.ID) > 64 || !actionIDRe.MatchString(a.ID) || ids[a.ID]:
			return nil, errors.New("invalid or repeated action ID")
		case a.Title == "" || len(a.Title) > 64 || !utf8.ValidString(a.Title) || strings.ContainsFunc(a.Title, func(r rune) bool { return r < 0x20 || r == 0x7f }):
			return nil, errors.New("invalid action title")
		case a.Icon != "" && !plugin.ValidActionIcon(a.Icon):
			return nil, errors.New("invalid action icon")
		case a.Effect != plugin.ActionEffectCommitText && a.Effect != plugin.ActionEffectOpenURL && a.Effect != plugin.ActionEffectNotify && a.Effect != plugin.ActionEffectExportFile:
			return nil, errors.New("invalid action effect")
		case a.TimeoutMS < 0 || a.TimeoutMS > 300000:
			return nil, errors.New("action timeout is outside 0..300000ms")
		case len(a.Accepts) == 0 || len(a.Accepts) > 4:
			return nil, errors.New("invalid action input types")
		case len(a.Placements) == 0 || len(a.Placements) > 6:
			return nil, errors.New("invalid action placements")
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

func (a *Action) validateInputs() error {
	for i, kind := range a.Accepts {
		if (kind != "text" && kind != "image" && kind != "files" && kind != "directory") || slices.Contains(a.Accepts[:i], kind) {
			return errors.New("invalid or repeated action input type")
		}
	}
	for i, placement := range a.Placements {
		switch placement {
		case plugin.ActionPlacementHistoryItemMenu, plugin.ActionPlacementHistoryContextMenu,
			plugin.ActionPlacementHistoryToolbar, plugin.ActionPlacementHistoryActionBarMore,
			plugin.ActionPlacementQuickPanel, plugin.ActionPlacementCue:
		default:
			return errors.New("invalid action placement")
		}
		if slices.Contains(a.Placements[:i], placement) {
			return errors.New("repeated action placement")
		}
	}
	hasCuePlacement := slices.Contains(a.Placements, plugin.ActionPlacementCue)
	if hasCuePlacement && a.Cue == nil {
		return errors.New("cue placement requires a cue block")
	}
	if !hasCuePlacement && a.Cue != nil {
		return errors.New("cue block requires cue placement")
	}
	if a.Cue == nil {
		return nil
	}
	a.Cue = CloneCue(a.Cue)
	return a.validateCue()
}

func validatePostActions(effect string, posts []string) error {
	switch effect {
	case plugin.ActionEffectNotify:
		if len(posts) > 1 || (len(posts) == 1 && posts[0] != plugin.ActionPostNone) {
			return errors.New("notify action only supports none post action")
		}
		return nil
	case plugin.ActionEffectOpenURL, plugin.ActionEffectExportFile:
		if len(posts) > 2 {
			return errors.New("invalid action post actions for " + effect)
		}
	default:
		if len(posts) == 0 || len(posts) > 4 {
			return errors.New("invalid action post actions")
		}
	}
	for i, post := range posts {
		if effect == plugin.ActionEffectCommitText {
			switch post {
			case plugin.ActionPostCopy, plugin.ActionPostNotify, plugin.ActionPostPresent, plugin.ActionPostSelect, plugin.ActionPostNone:
			default:
				return errors.New("invalid action post action")
			}
		} else if post != plugin.ActionPostNotify && post != plugin.ActionPostNone {
			return errors.New(effect + " action only supports none or notify post actions")
		}
		if slices.Contains(posts[:i], post) {
			return errors.New("repeated action post action")
		}
	}
	if len(posts) > 1 && slices.Contains(posts, plugin.ActionPostNone) {
		return errors.New("post action none cannot be combined with other post actions")
	}
	return nil
}

func (a *Action) validateCue() error {
	cs := a.Cue
	if cs.Priority < -1000 || cs.Priority > 1000 {
		return errors.New("action cue priority must be within -1000..1000")
	}
	if len(cs.Origins) == 0 || len(cs.Origins) > 4 {
		return errors.New("action cue origins must be non-empty")
	}
	for i, o := range cs.Origins {
		switch o {
		case "local_system", "remote_device", "explicit", "external":
		default:
			return errors.New("invalid action cue origin")
		}
		if slices.Contains(cs.Origins[:i], o) {
			return errors.New("repeated action cue origin")
		}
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

func (a *Action) validateCueMatch(m *plugin.ActionCueMatch) error {
	if m == nil {
		m = &plugin.ActionCueMatch{}
	}
	if len(m.RequiredTags) > rpc.MaxTags {
		return errors.New("too many action cue required tags")
	}
	if !validTags(m.RequiredTags) {
		return errors.New("invalid or repeated action cue required tag")
	}
	if m.Regex != "" {
		if len(m.Regex) > plugin.MaxCueRegexBytes || !utf8.ValidString(m.Regex) {
			return errors.New("action cue regex exceeds limit or is not valid UTF-8")
		}
		pattern, err := regexp.Compile(m.Regex)
		if err != nil {
			return errors.New("invalid action cue regex")
		}
		a.Pattern = pattern
	}
	if m.MinBytes < 0 || m.MaxBytes < 0 || (m.MinBytes > 0 && m.MaxBytes > 0 && m.MinBytes > m.MaxBytes) {
		return errors.New("invalid action cue byte bounds")
	}
	if len(m.MIME) > 16 {
		return errors.New("too many action cue mime patterns")
	}
	seenMIME := map[string]bool{}
	for _, mt := range m.MIME {
		norm := strings.ToLower(strings.TrimSpace(mt))
		if norm == "" || len(norm) > 128 || !utf8.ValidString(norm) || seenMIME[norm] {
			return errors.New("invalid or repeated action cue mime pattern")
		}
		seenMIME[norm] = true
	}
	if slices.Equal(a.Accepts, []string{"text"}) && len(m.RequiredTags) == 0 && m.Regex == "" && m.MinBytes == 0 && m.MaxBytes == 0 {
		return errors.New("text-only cue action must declare at least one match predicate (required_tags, regex, min_bytes, or max_bytes)")
	}
	return nil
}
