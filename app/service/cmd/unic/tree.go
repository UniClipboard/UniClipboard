package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/releaseinfo"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func jsonFlag(fs *pflag.FlagSet, def bool) *bool { return fs.Bool("json", def, "output JSON") }

func (*stringSliceFlag) Type() string { return "target" }

// Go flag accepted a single dash for any name. Only normalize option tokens,
// never values (which can themselves start with a dash) or literal arguments.
func normalizeOptions(fs *pflag.FlagSet, args []string) []string {
	out := append([]string(nil), args...)
	for i := 0; i < len(out); i++ {
		a := out[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		if !strings.HasPrefix(a, "--") {
			out[i] = "-" + a
		}
		name, _, equals := strings.Cut(out[i][2:], "=")
		if f := fs.Lookup(name); f != nil && !equals && f.NoOptDefVal == "" {
			i++
		}
	}
	return out
}

func parse(fs *pflag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(normalizeOptions(fs, args)); err != nil {
		return nil, optionError(err)
	}
	return fs.Args(), nil
}

type commandTree struct {
	root     *cobra.Command
	selected *cobra.Command
	original []string
	code     int
	leaves   map[*cobra.Command]leaf
}

func newTree() *commandTree {
	root := &cobra.Command{Use: "unic", SilenceUsage: true, SilenceErrors: true}
	root.CompletionOptions.DisableDefaultCmd = true
	bindGlobals(root.PersistentFlags())
	root.Flags().Bool("version", false, "print version")
	tree := &commandTree{root: root, leaves: make(map[*cobra.Command]leaf)}
	byPath := map[string]*cobra.Command{"": root}
	add := func(path string) *cobra.Command {
		parent := root
		prefix := ""
		for word := range strings.FieldsSeq(path) {
			prefix = strings.TrimSpace(prefix + " " + word)
			node := byPath[prefix]
			if node == nil {
				node = &cobra.Command{Use: word, Hidden: word == "dev" || parent.Hidden, ValidArgsFunction: cobra.NoFileCompletions}
				parent.AddCommand(node)
				byPath[prefix] = node
			}
			parent = node
		}
		return parent
	}
	for _, l := range catalog {
		c := add(l.Name)
		tree.leaves[c] = l
		for _, a := range l.Aliases {
			if !strings.HasPrefix(a, "-") {
				c.Aliases = append(c.Aliases, a)
			}
		}
	}
	for alias, path := range firstWord {
		if !strings.HasPrefix(alias, "-") {
			byPath[path].Aliases = []string{alias}
		}
	}
	tree.addForms(add, byPath)
	version := add("version")
	version.RunE = func(cmd *cobra.Command, args []string) error {
		releaseinfo.Print(os.Stdout, "unic", "cli", append([]string{"version"}, args...), 0)
		return nil
	}
	for path, c := range byPath {
		if c == root {
			continue
		}
		if l, ok := tree.leaves[c]; ok {
			c.RunE = tree.runner(l)
		}
		if path == "config set" || path == "config apply" {
			c.Long = configUsage
		}
		if usage, ok := helpForCommand(path); ok {
			c.Long = usage
		}
		bindOptions(c, path)
	}
	root.SetHelpCommand(byPath["help"])
	return tree
}

func bindOptions(c *cobra.Command, path string) {
	fs := c.Flags()
	declareOptions(fs, path)
	if path == "completion" {
		c.ValidArgsFunction = cobra.FixedCompletions(shells, cobra.ShellCompDirectiveNoFileComp)
	}
	fs.VisitAll(func(f *pflag.Flag) {
		var choices []string
		switch f.Name {
		case "type":
			choices = []string{"text", "image", "files"}
			if strings.HasPrefix(path, "recv") {
				choices = receiveKinds
			}
		case "origin":
			choices = []string{"local_system", "remote_device"}
		case "to":
			choices = []string{"all"}
		case "text", "images", "files":
			if path == "device path policy" {
				choices = []string{"bidirectional", "send_only", "receive_only", "disabled"}
			}
		}
		if len(choices) > 0 {
			if err := c.RegisterFlagCompletionFunc(f.Name, cobra.FixedCompletions(choices, cobra.ShellCompDirectiveNoFileComp)); err != nil {
				panic(err)
			}
		}
	})
}

func declareOptions(fs *pflag.FlagSet, path string) {
	switch path {
	case "send":
		sendFlags(fs)
	case "recv", "recv wait":
		recvWaitFlags(fs)
	case "init":
		initFlags(fs, false)
	case "migrate":
		migrateFlags(fs)
	case "daemon start":
		daemonStartFlags(fs, false)
	case "daemon logs":
		daemonLogsFlags(fs)
	case "history list":
		historyListFlags(fs)
	case "history send":
		historySendFlags(fs)
	case "history show":
		historyShowFlags(fs)
	case "history use":
		historyUseFlags(fs)
	case "history export":
		historyExportFlags(fs)
	case "history delete":
		historyDeleteFlags(fs)
	case "history tag":
		historyTagFlags(fs)
	case "history action":
		historyActionFlags(fs)
	case "device rename":
		deviceRenameFlags(fs)
	case "dev logs level":
		logsLevelFlags(fs)
	case "dev logs export":
		logsExportFlags(fs)
	case "dev copy":
		fs.BoolP("file", "f", false, "submit files")
	case "device list":
		fs.Bool("refresh", false, "refresh connectivity")
	case "device addr", "pair", "device add":
		fs.String("backend", "", "backend instance")
		if path != "device addr" {
			fs.Bool("no-qr", false, "omit QR code")
		}
	case "device path policy":
		for _, n := range []string{"text", "images", "files"} {
			fs.String(n, "", "sync direction")
		}
	case "cloud login":
		fs.String("cloud-url", "", "Cloud origin")
		fs.Bool("no-browser", false, "print the URL")
		fs.Bool("no-relay", false, "skip Hybrid Relay")
	case "cloud logout":
		fs.Bool("keep-relay", false, "keep relay settings")
	case "channel pair":
		fs.Bool("resume", false, "resume pairing")
	case "plugin install":
		for _, n := range []string{"enable", "replace", "build"} {
			fs.Bool(n, false, n)
		}
		for _, n := range []string{"ref", "path", "mirror"} {
			fs.String(n, "", n)
		}

	}
}

func (t *commandTree) resolve(cmd string, args []string) (leaf, []string, error) {
	if to, ok := firstWord[cmd]; ok {
		cmd = to
	}
	words := append([]string{cmd}, args...)
	// Only consecutive command words can select a child. Cobra normally
	// searches past flags, which would reinterpret positional data.
	n := 0
	for n < len(words) && !strings.HasPrefix(words[n], "-") {
		n++
	}
	c, _, err := t.root.Find(words[:n])
	if err == nil && c != t.root {
		t.selected = c
		if cmd != "help" && wantsHelp(args) {
			path := strings.TrimPrefix(c.CommandPath(), t.root.Name()+" ")
			if c.Long == "" && path != "config path" {
				path = cmd
			}
			return leaf{Name: path, Requirement: reqLocal, Completion: doneNone}, []string{"--help"}, nil
		}
		if l, ok := t.leaves[c]; ok {
			left := words[len(strings.Fields(l.Name)):]

			return l, left, nil
		}
	}
	if usage, ok := groupUsage[cmd]; ok {
		if len(args) == 0 {
			return leaf{}, nil, usageError(usage)
		}
		return leaf{}, nil, usageError(fmt.Sprintf("unknown %s command %q\n\n%s", cmd, args[0], usage))
	}
	switch cmd {
	case "submission", "capabilities", "watch", "logs", "diagnostics", "cache", "copy", "paste":
		return leaf{}, nil, usageError(fmt.Sprintf("%q is a development command: run `unic dev %s`", cmd, cmd))
	}
	return leaf{}, nil, usageError(fmt.Sprintf("unknown command %q (try `unic help`)", cmd))
}

type handler func(context.Context, *api.Client, []string) error

func (t *commandTree) execute(original, words []string) int {
	t.original = original
	l, left, err := t.resolve(words[0], words[1:])
	if err != nil {
		return report(original, err)
	}
	if l.Name != "help" && wantsHelp(left) && t.selected.Long != "" {
		fmt.Print(t.selected.Long)
		return 0
	}
	if t.selected == nil || t.selected.RunE == nil {
		return report(original, usageError("missing command"))
	}
	if err = t.selected.RunE(t.selected, left); err != nil {
		return report(original, err)
	}
	return t.code
}

func (t *commandTree) runner(l leaf) func(*cobra.Command, []string) error {
	name := l.Name
	run := businessHandler(name)
	return func(cmd *cobra.Command, args []string) error {
		switch name {
		case "help":
			return showHelp(args)
		case "completion":
			return generateCompletion(t.root, args, os.Stdout)
		case "init":
			t.code = runInit(args, os.Stdin, os.Stdout, os.Stderr, globalJSON)
		case "migrate":
			if globalJSON && !jsonRequested(args) {
				args = append(append([]string{}, args...), "--json")
			}
			t.code = runMigration(args, os.Stdin, os.Stdout, os.Stderr)
		default:
			if strings.HasSuffix(name, " help") {
				fmt.Print(cmd.Long)
				return nil
			}
			if l.Conditional != "" && hasFlag(args, l.Conditional) {
				l.Requirement = reqServiceClipboard
			}
			t.code = runBusiness(t.original, l, args, run)
		}
		return nil
	}
}

func businessHandler(name string) handler {
	group, sub, _ := strings.Cut(name, " ")
	switch group {
	case "history":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runHistory(ctx, c, append([]string{sub}, args...))
		}
	case "plugin":
		if sub == "" {
			return func(ctx context.Context, c *api.Client, args []string) error { return runPlugin(ctx, args) }
		}
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runPluginSettings(ctx, c, name, args)
		}
	case "cloud":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runCloudCmd(ctx, sub, args, globalJSON)
		}
	case "daemon":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runDaemonCmd(ctx, sub, args, globalJSON)
		}
	case "service":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runAutostart(ctx, sub, args, globalJSON)
		}
	case "profile":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runProfileCmd(ctx, sub, args, globalJSON)
		}
	case "doctor":
		return func(ctx context.Context, c *api.Client, args []string) error { return runDoctor(ctx, args, globalJSON) }
	}
	switch name {
	case "api token show", "api token rotate":
		return func(ctx context.Context, c *api.Client, args []string) error { return runExternalAPI(ctx, name, args) }
	case "send":
		return runSubmit
	case "dev submission":
		return executeDevSubmission
	case "recv":
		return runReceive
	case "dev capabilities":
		return executeDevCapabilities
	case "dev logs level":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runLogLevels(ctx, c, append([]string{"level"}, args...))
		}
	case "dev logs export":
		return func(ctx context.Context, c *api.Client, args []string) error { return runLogExport(ctx, args) }

	case "dev diagnostics telemetry":
		return executeDevDiagnosticsTelemetry
	case "status":
		return func(ctx context.Context, c *api.Client, args []string) error { return runStatus(ctx, args, globalJSON) }
	case "channel pair":
		return runChannelPair
	case "channel add", "device channel-add":
		return runChannelAdd
	case "channel pause", "channel resume", "channel remove":
		return executeChannelPause(name)
	case "device addr":
		return executeDeviceAddr
	case "dev cache":
		return executeDevCache
	case "config path":
		return executeConfigPath
	case "config":
		return executeConfig
	case "device path":
		return executeDevicePath
	case "device backends":
		return executeDeviceBackends
	case "device list":
		return executeDeviceList
	case "device rename":
		return runDeviceRename
	case "pair":
		return runPairCommand
	case "device add":
		return executeDeviceAdd
	case "device approve", "device reject":
		return executeDeviceApprove(name)
	case "device suggest":
		return runDeviceSuggest
	case "device suggestions":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runDeviceSuggest(ctx, c, append([]string{"list"}, args...))
		}
	case "device suggest-pair":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runDeviceSuggest(ctx, c, append([]string{"pair"}, args...))
		}
	case "device suggest-ignore":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runDeviceSuggest(ctx, c, append([]string{"ignore"}, args...))
		}
	case "device suggest-restore":
		return func(ctx context.Context, c *api.Client, args []string) error {
			return runDeviceSuggest(ctx, c, append([]string{"restore"}, args...))
		}
	case "device channel":
		return runChannelManage
	case "device remove":
		return executeDeviceRemove
	case "dev copy":
		return copyCmd
	case "dev paste":
		return executeDevPaste
	case "dev watch":
		return executeDevWatch
	}
	return nil
}

func optionError(err error) error {

	if e, ok := errors.AsType[*pflag.NotExistError](err); ok {
		return fmt.Errorf("flag provided but not defined: -%s", e.GetSpecifiedName())
	}
	if e, ok := errors.AsType[*pflag.ValueRequiredError](err); ok {
		return fmt.Errorf("flag needs an argument: -%s", e.GetFlag().Name)
	}
	if e, ok := errors.AsType[*pflag.InvalidValueError](err); ok {
		if e.GetFlag().Value.Type() == "bool" {
			return fmt.Errorf("invalid boolean value %q for -%s: parse error", e.GetValue(), e.GetFlag().Name)
		}
		return fmt.Errorf("invalid value %q for flag -%s: parse error", e.GetValue(), e.GetFlag().Name)
	}
	return err
}

// strictOptions preserves the spellings of commands that historically
// accepted only long switches. Values belong to the preceding option.
func strictOptions(path string, args []string) (*pflag.FlagSet, error) {
	fs := pflag.NewFlagSet(path, pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if path != "pair" && path != "plugin install" {
		jsonFlag(fs, globalJSON)
	}
	seenBackend := false
	declareOptions(fs, path)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if path == "plugin install" {
				return nil, usageError("invalid option")
			}
			continue
		}
		if !strings.HasPrefix(a, "--") || a == "--" {
			return nil, usageError("invalid option")
		}
		key, value, inline := strings.Cut(a[2:], "=")
		f := fs.Lookup(key)
		if f == nil || (inline && key != "backend" && key != "cloud-url") {
			return nil, usageError("invalid option")
		}
		if f.NoOptDefVal == "" && !inline {
			i++
			if i >= len(args) {
				return nil, usageError("flag needs an argument: " + a)
			}
			value = args[i]
		}
		if key == "backend" {
			if seenBackend || value == "" {
				return nil, usageError("invalid backend")
			}
			seenBackend = true
		}
		if path == "plugin install" && f.NoOptDefVal == "" && (value == "" || strings.HasPrefix(value, "--")) {
			return nil, usageError("missing plugin installation option value")
		}
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return fs, nil
}

func (t *commandTree) addForms(add func(string) *cobra.Command, byPath map[string]*cobra.Command) {
	// These forms share a lifecycle row in the stable JSON catalog.
	for _, path := range []string{"plugin install",
		"plugin list",
		"plugin instance add",
		"plugin enable",
		"plugin disable",
		"plugin uninstall",
		"plugin rollback",
		"plugin help",
		"config set",
		"config apply",
		"recv list",
		"recv show",
		"recv dismiss",
		"recv wait",
		"device path pause",
		"device path resume",
		"device path remove",
		"device path policy",
		"device suggest list",
		"device suggest pair",
		"device suggest ignore",
		"device suggest restore",
		"device channel pause",
		"device channel resume",
		"device channel remove",
		"help exit-codes"} {
		c := add(path)
		for p := c.Parent(); p != nil; p = p.Parent() {
			if l, ok := t.leaves[p]; ok {
				t.leaves[c] = l
				break
			}
		}
	}
	byPath["plugin list"].Aliases = []string{"ls"}
	byPath["device suggest list"].Aliases = []string{"ls"}
}
