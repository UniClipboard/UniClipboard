package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Times are advisory milliseconds for a search plus its replay. Only verified
// paths and the suite decide which cases exist. Every job rebuilds this layout.
type schedule struct {
	Costs      map[string]int    `json:"-"`
	Parts      []string          `json:"partitions"`
	Assignment map[string]string `json:"assignment"`
	Loads      []int             `json:"estimated_worker_ms"`
}

const (
	// Four single-worker JVMs per host. Leave time for the longest single case,
	// runner setup, artifact transfers and the final matrix audit.
	targetWorkMS  = 96_000
	maxModelParts = 14
)

func balance(cost map[string]int) schedule {
	s := schedule{Costs: cost, Assignment: map[string]string{}}
	ids := slices.Sorted(maps.Keys(cost))
	slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(cost[b], cost[a]) })
	total := 0
	for _, ms := range cost {
		total += ms
	}
	n := min(len(ids), maxModelParts, (total+targetWorkMS-1)/targetWorkMS)
	s.Loads = make([]int, n)
	for i := range n {
		s.Parts = append(s.Parts, fmt.Sprintf("tlc-%d", i))
	}
	for _, id := range ids {
		i := slices.Index(s.Loads, slices.Min(s.Loads))
		s.Assignment[id] = s.Parts[i]
		s.Loads[i] += cost[id]
	}
	return s
}

func (r Registry) layout(selected []Selection, times map[string]int) (schedule, error) {
	if times == nil {
		if err := read("formal/timings.json", &times); err != nil {
			times = nil
		}
	}
	cost := map[string]int{}
	var protocol, engines bool
	for _, item := range selected {
		d := r.Domains[item.Domain]
		protocol = protocol || d.Catalog != "" && d.Regression != ""
		engines = engines || d.Catalog != "" && d.Engines != ""
		cases, err := suite(item.Domain)
		if err != nil {
			return schedule{}, err
		}
		for id, c := range cases {
			if !slices.Contains(item.Groups, "*") && !slices.Contains(item.Groups, c.Group) {
				continue
			}
			key := item.Domain + "/" + id
			ms := times[key]
			if ms < 1 || ms > 480_000 {
				ms = 3000
				if c.Kind != "check" {
					ms *= 2
				}
			}
			cost[key] = ms
		}
	}
	s := balance(cost)
	if protocol {
		s.Parts = append(s.Parts, "protocol")
	}
	if engines {
		for i := range engineParts {
			s.Parts = append(s.Parts, fmt.Sprintf("engines-%d", i))
		}
	}
	return s, nil
}

func (s schedule) subset(domain string, cases map[string]Case, part string) map[string]Case {
	selected := map[string]Case{}
	for id, c := range cases {
		assigned := s.Assignment[domain+"/"+id]
		if assigned != "" && (part == "" || part == assigned) {
			selected[id] = c
		}
	}
	return selected
}

func (s schedule) runs(domain, part string, d Domain) bool {
	if part == "" {
		return true
	}
	if !strings.HasPrefix(part, "tlc-") {
		return d.Catalog != "" && (part == "protocol" || d.Engines != "")
	}
	for key, p := range s.Assignment {
		if p == part && strings.HasPrefix(key, domain+"/") {
			return true
		}
	}
	return false
}
