package browse

import (
	"fmt"
	"strings"
)

func (d *View) RelaxSearch(dim string) {
	d.ApplyFilters(d.Filters().Without(dim))
	s := &d.Search
	if dim == "query" {
		s.Buffer, s.Last = "", ""
		s.Start, s.End = 0, 0
		s.Open = false
	}
	// Keep an unfinished suggestion out of the query, just as in the trial.
	s.Refresh(d)
}

func (d *View) ActiveRelaxations() []Relaxation {
	dims, queries := d.Filters().RelaxationTrials()
	limit := 4
	if d.Multiple {
		limit = 3
		d.History.RequestCounts(queries)
	}
	var out []Relaxation
	for i, query := range queries {
		count, _ := d.History.Count(query)
		if count > 0 {
			dim := dims[i]
			out = append(out, Relaxation{ID: dim, Label: d.relaxationLabel(dim), Count: int(count)})
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

func (d *View) ExtraTagLabels() string {
	navTag, scoped := strings.CutPrefix(d.Scope.Value, "tag:")
	var names []string
	for _, id := range d.Search.Tags {
		if !scoped || id != navTag {
			names = append(names, d.TagLabel(id))
		}
	}
	return strings.Join(names, ", ")
}

func (d *View) relaxationLabel(dim string) string {
	if d.Multiple {
		return d.Tr(map[string]string{"favorite": "去掉 ★ 已收藏", "type": "去掉所有类型", "tag": "去掉所有标签", "time": "时间范围扩大到全部", "source": "包含所有设备", "extension": "去掉扩展名限制"}[dim])
	}
	switch dim {
	case "scope":
		scopeName := d.Tr("已收藏")
		if tag, ok := strings.CutPrefix(d.Scope.Value, "tag:"); ok {
			scopeName = fmt.Sprintf(d.Tr("标签「%s」"), d.TagLabel(tag))
		} else if id, ok := strings.CutPrefix(d.Scope.Value, "device:"); ok {
			scopeName = fmt.Sprintf(d.Tr("设备「%s」"), d.SourceName(id))
		}
		return fmt.Sprintf(d.Tr("在「全部项目」中查找（退出%s）"), scopeName)
	case "time":
		return fmt.Sprintf(d.Tr("移除时间限制「%s」"), d.TimeRangeLabel(d.Search.TimeRange))
	case "type":
		return fmt.Sprintf(d.Tr("不限内容类型（移除「%s」）"), d.Tr(d.Search.KindLabel()))
	case "source":
		return fmt.Sprintf(d.Tr("不限来源设备（移除「%s」）"), d.SourceName(d.Search.SourceID()))
	case "tag":
		return fmt.Sprintf(d.Tr("移除标签「%s」"), d.ExtraTagLabels())
	case "extension":
		return fmt.Sprintf(d.Tr("移除扩展名「%s」"), "."+d.Search.Extension)
	case "favorite":
		return d.Tr("移除「仅看已收藏」限制")
	default:
		return fmt.Sprintf(d.Tr("清除关键词 “%s”，仅保留筛选条件"), Truncate(strings.TrimSpace(d.Search.Query), 16))
	}
}

func (d *View) TimeRangeLabel(v string) string {
	return d.Tr(SearchChoiceLabel(Times, v))
}
