// Package realconfig validates inventories shared by the real harness and benchmarks.
package realconfig

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

type Lab struct {
	Version int             `toml:"version"`
	Nodes   map[string]Node `toml:"nodes"`
	Suite   Suite           `toml:"suite"`
}
type Node struct {
	Transport string `toml:"transport"`
	Host      string `toml:"host"`
	VM        string `toml:"vm"`
}
type Suite struct {
	DirectoryBytes        []int64  `toml:"directory_bytes" json:"directory_bytes,omitempty"`
	ReceiveTimeoutSeconds int      `toml:"receive_timeout_seconds" json:"receive_timeout_seconds"`
	Topology              string   `toml:"topology" json:"topology"`
	Repetitions           int      `toml:"repetitions" json:"repetitions"`
	Scenarios             []string `toml:"scenarios" json:"scenarios"`
	TextBytes             []int64  `toml:"text_bytes" json:"text_bytes"`
	PNGPixels             []int    `toml:"png_pixels" json:"png_pixels"`
	FileBytes             []int64  `toml:"file_bytes" json:"file_bytes"`
	HTMLBytes             []int64  `toml:"html_bytes" json:"html_bytes"`
}

var NodeLabel = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}$`)

// Read loads a general-purpose real lab.
func Read(path string) (Lab, error) {
	return read(path, []string{"contract", "pairwise", "mesh", "isolation"})
}

// Benchmark permits only transfer measurements. Shared hosts are reserved
// for the built-in local pair. Hide user-supplied node labels in reports.
func Benchmark(path string, local bool) (Lab, error) {
	c, err := read(path, nil)
	if err != nil {
		return Lab{}, errors.New("invalid sync benchmark inventory or payload selection")
	}
	if len(c.Nodes) < 2 || (local && len(c.Nodes) != 2) {
		return Lab{}, errors.New("expected at least two devices")
	}
	for _, scenario := range c.Suite.Scenarios {
		if scenario != "pairwise" && scenario != "mesh" {
			return Lab{}, errors.New("sync benchmarks accept only pairwise or mesh")
		}
	}
	nodes := make(map[string]Node, len(c.Nodes))
	seen := map[Node]bool{}
	for i, name := range slices.Sorted(maps.Keys(c.Nodes)) {
		n := c.Nodes[name]
		if (local && n.Transport != "local") || (!local && seen[n]) {
			return Lab{}, errors.New("invalid or duplicate device endpoint")
		}
		seen[n] = true
		nodes[fmt.Sprintf("node%d", i+1)] = n
	}
	c.Nodes = nodes
	c.Suite.Repetitions = 1
	return c, nil
}

func read(path string, scenarios []string) (Lab, error) {
	c := Lab{Suite: Suite{ReceiveTimeoutSeconds: 180, Topology: "mesh", Repetitions: 3, Scenarios: scenarios, TextBytes: []int64{1, 1024, 65536, 1048576}, PNGPixels: []int{16, 256, 1024}, FileBytes: []int64{0, 1024, 1048576, 16777216, 104857600}, HTMLBytes: []int64{1024, 65536, 1048576}}}
	md, err := toml.DecodeFile(path, &c)
	if err != nil {
		return c, errors.New("cannot decode lab configuration")
	}
	if len(md.Undecoded()) != 0 {
		return c, fmt.Errorf("unknown lab configuration field: %s", md.Undecoded()[0])
	}
	if c.Version != 1 || len(c.Nodes) == 0 {
		return c, errors.New("version=1 and at least one node are required")
	}
	if err := validateNodes(c.Nodes); err != nil {
		return c, err
	}
	return c, validateSuite(c.Suite)
}

func validateNodes(nodes map[string]Node) error {
	for name, n := range nodes {
		if !NodeLabel.MatchString(name) {
			return errors.New("invalid node label")
		}
		switch n.Transport {
		case "local":
			if n.Host != "" || n.VM != "" {
				return fmt.Errorf("local node %s cannot have a host or vm", name)
			}
		case "ssh":
			if n.VM != "" || n.Host == "" || strings.HasPrefix(n.Host, "-") || strings.ContainsAny(n.Host, " \t\r\n\x00") {
				return fmt.Errorf("invalid SSH host for %s", name)
			}
		case "parallels":
			if n.Host != "" || n.VM == "" || strings.HasPrefix(n.VM, "-") || strings.ContainsAny(n.VM, "\r\n\x00") {
				return fmt.Errorf("invalid Parallels vm for %s", name)
			}
		default:
			return fmt.Errorf("node %s requires transport=local, ssh or parallels", name)
		}
	}
	return nil
}

func validateSuite(s Suite) error {
	if s.ReceiveTimeoutSeconds < 1 || s.ReceiveTimeoutSeconds > 900 {
		return errors.New("receive_timeout_seconds must be between 1 and 900")
	}
	if s.Topology != "mesh" || s.Repetitions < 1 || s.Repetitions > 1000 {
		return errors.New("suite requires topology=mesh and repetitions between 1 and 1000")
	}
	seen := map[string]bool{}
	for _, v := range s.Scenarios {
		if seen[v] {
			return errors.New("duplicate scenario")
		}
		seen[v] = true
		switch v {
		case "contract", "pairwise", "mesh", "isolation", "directory", "directory-revoke", "directory-crash", "wake-refresh", "binding-policy", "transfer-progress":
		default:
			return fmt.Errorf("unknown scenario: %s", v)
		}
	}
	if len(s.Scenarios) == 0 {
		return errors.New("at least one scenario is required")
	}
	return validatePayloads(s)
}

func validatePayloads(s Suite) error {
	for _, n := range s.TextBytes {
		if n < 1 || n > 64<<20 {
			return errors.New("text_bytes must be between 1 and 64 MiB")
		}
	}
	for _, n := range s.HTMLBytes {
		if n < 1 || n > 16<<20 {
			return errors.New("html_bytes must be between 1 and 16 MiB")
		}
	}
	for _, n := range s.FileBytes {
		if n < 0 || n > 100<<20 {
			return errors.New("file_bytes must be between 0 and 100 MiB")
		}
	}
	for _, n := range s.PNGPixels {
		if n < 1 || n > 2048 {
			return errors.New("png_pixels must be between 1 and 2048")
		}
	}
	for _, n := range s.DirectoryBytes {
		if n != 0 && n != 1024 && n != 16<<20 {
			return errors.New("directory_bytes supports 0, 1024 and 16777216")
		}
	}
	if len(s.DirectoryBytes)+len(s.TextBytes)+len(s.HTMLBytes)+len(s.FileBytes)+len(s.PNGPixels) == 0 {
		return errors.New("at least one payload size is required")
	}
	return nil
}
