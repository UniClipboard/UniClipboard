package history

import (
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Filters applies the same edit to trial counts and the accepted search.
// Multiple enables the panel's multi-value type and source controls.
type Filters struct {
	desktopmodel.HistoryCriteria
	Multiple bool
}

func (c Filters) Query() engineapi.HistorySearchQuery { return Query(c.HistoryCriteria) }

func singleSearchValue(value string) []string {
	if value == "" {
		return nil
	}
	return []string{value}
}

func (c Filters) sourceID() string {
	if len(c.Sources) == 1 {
		return c.Sources[0]
	}
	return ""
}

func (c Filters) Selected(dim, value string) bool {
	switch dim {
	case "favorite":
		return c.Favorite
	case "type":
		return slices.Contains(c.Types, value)
	case "source":
		return slices.Contains(c.Sources, value)
	case "tag":
		return slices.Contains(c.Tags, value)
	case "time":
		return c.TimeRange == value
	case "extension":
		return c.Extension == value
	}
	return false
}

// Never mutate a slice shared with a trial count, the previous edit or a
// dismissed panel. A blank value removes the entire dimension.
func editSearchValues(values []string, value string, multiple bool) []string {
	if value == "" || !multiple {
		return singleSearchValue(value)
	}
	if i := slices.Index(values, value); i >= 0 {
		if len(values) == 1 {
			return nil
		}
		return slices.Delete(slices.Clone(values), i, i+1)
	}
	return append(slices.Clip(values), value)
}

func (c Filters) Edit(dim, value string) Filters {
	switch dim {
	case "type":
		c.Types = editSearchValues(c.Types, value, c.Multiple)
	case "favorite":
		if value != "" && c.Scope == "pinned" {
			c.Scope = "all"
			c.Favorite = false
		} else {
			c.Favorite = value != "" && !c.Favorite
		}
	case "tag":
		c.Tags = editSearchValues(c.Tags, value, true)
	case "source":
		c.Sources = editSearchValues(c.Sources, value, c.Multiple)
	case "time":
		c.TimeRange = value
	case "extension":
		c.Extension = strings.TrimPrefix(strings.ToLower(value), ".")
	}
	if (dim == "tag" && strings.HasPrefix(c.Scope, "tag:")) || (dim == "source" && strings.HasPrefix(c.Scope, "device:")) {
		c.Scope = "all"
	}
	return c
}

// The filter popover toggles a selected value off. A suggestion replaces a
// single-choice value, while a selected tag can be toggled in either control.
func (c Filters) Toggle(dim, value string) Filters {
	if dim != "tag" && dim != "favorite" && c.Selected(dim, value) {
		value = ""
	}
	return c.Edit(dim, value)
}

func (c Filters) Without(dim string) Filters {
	switch dim {
	case "query":
		c.Text = ""
	case "scope":
		if id, ok := strings.CutPrefix(c.Scope, "tag:"); ok && slices.Contains(c.Tags, id) {
			c.Tags = editSearchValues(c.Tags, id, true)
		}
		if id, ok := strings.CutPrefix(c.Scope, "device:"); ok && c.sourceID() == id {
			c.Sources = nil
		}
		c.Scope = "all"
	case "tag":
		c.Tags = nil
		if id, ok := strings.CutPrefix(c.Scope, "tag:"); ok {
			c.Tags = singleSearchValue(id)
		}
	default:
		return c.Edit(dim, "")
	}
	return c
}

func (c Filters) HasExtraTagFilter() bool {
	tags := c.Tags
	if len(tags) == 0 {
		return false
	}
	if strings.HasPrefix(c.Scope, "tag:") && len(tags) == 1 && tags[0] == strings.TrimPrefix(c.Scope, "tag:") {
		return false
	}
	return true
}

func (c Filters) HasExtraSourceFilter() bool {
	if c.sourceID() == "" || c.sourceID() == "all" {
		return false
	}
	if strings.HasPrefix(c.Scope, "device:") && c.sourceID() == strings.TrimPrefix(c.Scope, "device:") {
		return false
	}
	return true
}

func (c Filters) HasExtraFavoriteFilter() bool {
	return c.Favorite && c.Scope != "pinned"
}

func (c Filters) HasActiveSearchOrFilter() bool {
	return strings.TrimSpace(c.Text) != "" ||
		len(c.Types) > 0 ||
		(c.TimeRange != "" && c.TimeRange != "all") ||
		c.Extension != "" ||
		c.HasExtraFavoriteFilter() ||
		c.HasExtraTagFilter() ||
		c.HasExtraSourceFilter()
}

// Keep the display order and number of suggestions specific to each window.
// Counts and actions both remove one dimension from the same scoped search.
func (c Filters) RelaxationTrials() ([]string, []engineapi.HistorySearchQuery) {

	var dims []string
	var queries []engineapi.HistorySearchQuery
	add := func(dim string, enabled bool) {
		if enabled {
			dims = append(dims, dim)
			queries = append(queries, c.Without(dim).Query())
		}
	}
	if c.Multiple {
		add("favorite", c.Favorite)
		add("type", len(c.Types) != 0)
		add("tag", len(c.Tags) != 0)
		add("time", c.TimeRange != "")
		add("source", len(c.Sources) != 0)
		add("extension", c.Extension != "")
	} else {
		add("scope", c.Scope != "all" && c.Scope != "")
		scopes := len(dims)
		add("time", c.TimeRange != "" && c.TimeRange != "all")
		add("type", len(c.Types) != 0)
		add("source", c.HasExtraSourceFilter())
		add("tag", c.HasExtraTagFilter())
		add("extension", c.Extension != "")
		add("favorite", c.HasExtraFavoriteFilter())
		add("query", strings.TrimSpace(c.Text) != "" && len(dims) > scopes)
	}
	return dims, queries
}
