// Command formalcheck runs bounded TLC suites and audits saved evidence.
package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

const jarHash = "936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88"
const temporal = "Temporal properties were violated"

//go:embed main.go tlc.go
var runnerFiles embed.FS

func runnerHash() string {
	h := sha256.New()
	for _, file := range []string{"main.go", "tlc.go"} {
		data, _ := runnerFiles.ReadFile(file)
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func digest(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return hash(b)
}

func read(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func save(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func git(args ...string) (string, error) {
	b, e := exec.Command("git", args...).Output()
	return strings.TrimSpace(string(b)), e
}

func folder(domain, prefix string) (string, error) {
	root := os.Getenv("UNIC_FORMAL_OUT")
	if root == "" {
		root = filepath.Join(".artifacts", "formalcheck")
	}
	root = filepath.Join(root, domain)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, prefix+time.Now().UTC().Format("20060102-150405")+"-")
}

type Case struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Config   string   `json:"config"`
	Target   string   `json:"target"`
	Terminal bool     `json:"allow_terminal"`
	Group    string   `json:"-"`
	Modules  []string `json:"-"`
}

func (c Case) id() string { return c.Group + "/" + c.Name }

func (c Case) module() string { return filepath.Base(c.Modules[0]) }

func (c Case) options() []string {
	opts := []string{"-workers", "1", "-seed", "1", "-fp", "0"}
	// Periodic liveness checks see a different partial graph under CPU contention.
	// Search the complete graph so replay compares the same counterexample.
	if c.Target == temporal {
		opts = append(opts, "-lncheck", "final")
	}
	if c.Terminal {
		opts = append(opts, "-deadlock")
	}
	return opts
}

func (c Case) properties() []string {
	var names []string
	for line := range strings.SplitSeq(c.Config, "\n") {
		words := strings.Fields(line)
		if len(words) > 1 && (words[0] == "INVARIANT" || words[0] == "PROPERTY") {
			names = append(names, words[1:]...)
		}
	}
	return names
}

func (c Case) targetName() string {
	if c.Target == temporal {
		var names []string
		for line := range strings.SplitSeq(c.Config, "\n") {
			words := strings.Fields(line)
			if len(words) > 0 && words[0] == "PROPERTY" {
				names = append(names, words[1:]...)
			}
		}
		if len(names) == 1 {
			return names[0]
		}
		return ""
	}
	if c.Target == "" {
		return ""
	}
	s := strings.Fields(c.Target)
	return s[len(s)-3]
}

type Suite struct {
	Domain string
	Groups map[string]struct {
		Modules []string
		Cases   []Case
	}
}

// Decode only the JSON-compatible YAML subset. A merge key can otherwise hide
// a duplicate field before schema validation ever sees it.
func checkNode(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode || n.Anchor != "" || n.Tag == "!!merge" {
		return fmt.Errorf("line %d: aliases, anchors and merges unsupported", n.Line)
	}
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && child.Tag != "!!str" {
			return fmt.Errorf("line %d: non-string key", child.Line)
		}
		if err := checkNode(child); err != nil {
			return err
		}
	}
	return nil
}

func decode(data []byte, kind string, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var node yaml.Node
	if err := dec.Decode(&node); err != nil {
		return err
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return errors.New("expected a single YAML document")
	}
	if err := checkNode(&node); err != nil {
		return err
	}
	var raw any
	if err := node.Decode(&raw); err != nil {
		return err
	}
	var schema any
	path := "formal/schema/" + kind + ".schema.json"
	if err := read(path, &schema); err != nil {
		return err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(path, schema); err != nil {
		return err
	}
	compiled, err := compiler.Compile(path)
	if err != nil {
		return err
	}
	if err := compiled.Validate(raw); err != nil {
		return fmt.Errorf("%s: %w", kind, err)
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func load(domain, kind string, out any) error {
	b, err := os.ReadFile("formal/" + domain + "/" + kind + ".yaml")
	if err != nil {
		return err
	}
	return decode(b, kind, out)
}

func suite(domain string) (map[string]Case, error) {
	var s Suite
	if err := load(domain, "suite", &s); err != nil {
		return nil, err
	}
	if s.Domain != domain {
		return nil, errors.New("suite domain mismatch")
	}
	cases := map[string]Case{}
	for group, g := range s.Groups {
		seen := map[string]bool{}
		for _, m := range g.Modules {
			base := filepath.Base(m)
			if seen[base] || digest("formal/"+domain+"/"+m+".tla") == "" {
				return nil, fmt.Errorf("missing or conflicting module %s", m)
			}
			seen[base] = true
		}
		for _, c := range g.Cases {
			c.Group, c.Modules = group, g.Modules
			if _, ok := cases[c.id()]; ok {
				return nil, fmt.Errorf("duplicate case %s", c.id())
			}
			if c.Target != "" && !slices.Contains(c.properties(), c.targetName()) {
				return nil, fmt.Errorf("wrong or ambiguous target %s", c.id())
			}
			cases[c.id()] = c
		}
	}
	return cases, nil
}

type Options struct {
	Layout                                                           schedule
	Config                                                           Domain
	Output                                                           string
	GoTests                                                          map[string]string
	Op, Domain, Group, ID, Jar, Java, TLC, Sources, Replay, Baseline string
	Timeout, Jobs                                                    int
	Snapshot                                                         bool
	E2E                                                              []string
	Original                                                         Result
}

const usage = "formalcheck domains | dev --risk F0|F1|F2|F3 [--modeled] [--base REF] | affected [--base REF] | verify DOMAIN | verify --affected [--base REF] | list|check|mutate|probe|all|matrix DOMAIN | replay CASE_DIRECTORY"

var validDomain = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func run(args []string) (int, error) {
	if len(args) > 0 && (args[0] == "domains" || args[0] == "dev" || args[0] == "affected" || args[0] == "verify") {
		return command(args)
	}
	if len(args) < 2 {
		return 2, errors.New(usage)
	}
	o := Options{Op: args[0], Domain: args[1]}
	f := flag.NewFlagSet(o.Op, flag.ContinueOnError)
	if o.Op == "matrix" {
		f.StringVar(&o.TLC, "tlc", "", "TLC report.json")
		f.StringVar(&o.Baseline, "baseline", "", "prior matrix.json for Go declaration comparison")
		f.StringVar(&o.Sources, "sources", "", "source manifest")
		f.BoolVar(&o.Snapshot, "snapshot", false, "record dirty inputs before testing")
		f.Func("e2e", "E2E result.json (repeatable)", func(p string) error { o.E2E = append(o.E2E, p); return nil })
	} else {
		f.StringVar(&o.Group, "group", "", "model group")
		f.StringVar(&o.ID, "case", "", "group/name")
		f.StringVar(&o.Jar, "jar", os.Getenv("TLA2TOOLS_JAR"), "TLA+ tools 1.7.4")
		f.StringVar(&o.Java, "java", os.Getenv("TLC_JAVA"), "Java executable")
		f.IntVar(&o.Timeout, "timeout", 240, "seconds per case")
	}
	if err := f.Parse(args[2:]); err != nil {
		return 2, err
	}
	if f.NArg() != 0 {
		return 2, errors.New(usage)
	}
	if o.Op == "replay" {
		if o.Group != "" || o.ID != "" {
			return 2, errors.New("replay takes one directory")
		}
		o.Replay = o.Domain
		if err := read(filepath.Join(o.Replay, "result.json"), &o.Original); err != nil {
			return 2, err
		}
		o.Domain, o.ID = o.Original.Domain, o.Original.ID
		if o.ID == "" || o.Original.TraceHash == "" || o.Original.TraceHash != digest(filepath.Join(o.Replay, "trace.json")) {
			return 2, errors.New("missing or modified counterexample")
		}
	}
	if !validDomain.MatchString(o.Domain) {
		return 2, errors.New("invalid domain")
	}
	r, err := registry()
	if err != nil {
		return 2, err
	}
	var ok bool
	if o.Config, ok = r.Domains[o.Domain]; !ok {
		return 2, errors.New("unregistered domain")
	}
	cases, err := suite(o.Domain)
	if err != nil {
		return 2, err
	}
	if o.Op == "matrix" {
		if o.Config.Mode != "matrix" {
			return 2, errors.New("domain has no matrix")
		}
		return matrix(o, cases)
	}
	return runCases(o, cases)
}

func runCases(o Options, cases map[string]Case) (int, error) {
	var err error
	var selected []Case
	for _, c := range cases {
		if (o.Group == "" || o.Group == c.Group) && (o.ID == "" || o.ID == c.id()) && (o.Op == "list" || o.Op == "all" || o.Op == "replay" || o.Op == c.Kind) {
			selected = append(selected, c)
		}
	}
	if len(selected) == 0 {
		return 2, errors.New("no matching cases")
	}
	sort.Slice(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.id() < b.id()
	})
	if o.Op == "list" {
		for _, c := range selected {
			fmt.Println(c.id(), c.Kind, c.Target)
		}
		return 0, nil
	}
	if o.Timeout <= 0 || o.Timeout > int(time.Duration(1<<63-1)/time.Second) || digest(o.Jar) != jarHash {
		return 2, errors.New("use a positive timeout and the pinned TLA+ Tools 1.7.4 JAR")
	}
	if o.Java == "" {
		o.Java = "java"
	}
	if o.Java, err = exec.LookPath(o.Java); err != nil {
		return 2, err
	}
	if o.Java, err = filepath.Abs(o.Java); err != nil {
		return 2, err
	}
	if o.Jar, err = filepath.Abs(o.Jar); err != nil {
		return 2, err
	}
	return batch(o, selected)
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--help" || os.Args[1] == "-h") {
		fmt.Println(usage)
		return
	}
	code, err := run(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if code == 0 {
			code = 2
		}
	}
	os.Exit(code)
}
