package main

import (
	"sort"

	"github.com/uniclipboard/unic/e2e/realconfig"
)

var nodeLabel = realconfig.NodeLabel

type lab = realconfig.Lab
type nodeConfig = realconfig.Node
type suiteConfig = realconfig.Suite

func readLab(path string) (lab, error) { return realconfig.Read(path) }

func labels(c lab) []string {
	names := make([]string, 0, len(c.Nodes))
	for name := range c.Nodes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

type payload struct {
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}

func payloads(c suiteConfig) []payload {
	var out []payload
	for _, n := range c.DirectoryBytes {
		out = append(out, payload{"directory", n})
	}
	for _, n := range c.TextBytes {
		out = append(out, payload{"text", n})
	}
	for _, n := range c.PNGPixels {
		out = append(out, payload{"png", int64(n)})
	}
	for _, n := range c.FileBytes {
		out = append(out, payload{"file", n})
	}
	for _, n := range c.HTMLBytes {
		out = append(out, payload{"html", n})
	}
	return out
}

func plannedMeasurements(c lab) int {
	n := len(c.Nodes)
	enabled := map[string]bool{}
	for _, v := range c.Suite.Scenarios {
		enabled[v] = true
	}
	phases := 0
	if enabled["pairwise"] && (n != 2 || !enabled["mesh"]) {
		phases++
	}
	if enabled["mesh"] {
		phases++
	}
	return phases * n * (n - 1) * len(payloads(c.Suite)) * c.Suite.Repetitions
}
func plannedPayloadBound(c lab) int64 {
	var bytes int64
	for _, p := range payloads(c.Suite) {
		size := p.Size
		switch p.Kind {
		case "directory":
			switch p.Size {
			case 0:
				size = 226
			case 1024:
				size = 1024 * 1024
			}
			size += 512 << 10 // bounded directory metadata, separate from file bytes
		case "png":
			size = 4*size*size + (1 << 20)
		case "html":
			size = 2*size + 44
		}
		bytes += size
	}
	if len(payloads(c.Suite)) == 0 {
		return 0
	}
	return int64(plannedMeasurements(c)/len(payloads(c.Suite))) * bytes
}
