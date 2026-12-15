// Package sample defines one observation from a benchmark workload.
package sample

type Metric struct {
	Name         string  `json:"name"`
	Unit         string  `json:"unit"`
	Value        float64 `json:"value"`
	HigherBetter bool    `json:"higher_better"`
}
