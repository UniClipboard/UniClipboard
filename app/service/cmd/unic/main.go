// Command unic syncs the clipboard between your devices, peer to peer.
//
//	unic init           initialize a profile for first use
//	unic daemon start   run the background service (unicd)
//	unic <command>      see `unic help`; every command declares whether it needs unicd
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/pflag"

	"github.com/uniclipboard/unic/internal/climigration"
	api "github.com/uniclipboard/unic/internal/localapi"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

// Exit codes beyond 0, 1 (failed) and 2 (usage).
const (
	exitIncomplete        = 4 // committed, but the send, approval or window did not complete
	exitCleanup           = 5 // the command finished, but stopping its temporary service failed
	exitMigrationRequired = 6 // explicit first-run profile initialization is missing
)

// globalJSON records whether --json was passed as a global flag before the command.
var globalJSON bool

func main() { os.Exit(run(os.Args[1:])) }

func bindGlobals(fs *pflag.FlagSet) {
	fs.StringP("profile", "p", "", "use a named profile")
	fs.Bool("json", false, "output JSON where supported")
}

// Profile is global anywhere before --. JSON after the first command word
// belongs to the local parser, including its existing error behavior.
func parseGlobals(fs *pflag.FlagSet, args []string) (rest []string, profile string, jsonMode bool, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, value, inline := strings.Cut(a, "=")
		switch {
		case name == "-p" || name == "--profile":
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if value == "" {
				return nil, "", false, usageError("flag needs an argument: " + name)
			}
			if err := fs.Set("profile", value); err != nil {
				return nil, "", false, err
			}
		case len(rest) == 0 && (name == "--json" || name == "-json") && (!inline || value == "true"):
			if err := fs.Set("json", "true"); err != nil {
				return nil, "", false, err
			}
		default:
			rest = append(rest, a)
		}
	}
	profile, _ = fs.GetString("profile")
	jsonMode, _ = fs.GetBool("json")
	return rest, profile, jsonMode, nil
}

func run(args []string) int {
	// Reset process-global state for in-process test calls.
	_ = paths.SetProfile("")
	globalJSON = false
	current = nil

	if releaseinfo.Print(os.Stdout, "unic", "cli", args, 0) {
		return 0
	}
	if len(args) < 1 {
		fmt.Fprint(os.Stderr, usageText())
		return 2
	}

	if args[0] == "__complete" || args[0] == "__completeNoDesc" {
		for _, word := range args[1:] {
			if word == "dev" || strings.HasPrefix(word, "__complete") {
				fmt.Println(":4")
				return 0
			}
		}
		root := newTree(entryName()).root
		root.SetErr(io.Discard)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			return report(args, err)
		}
		return 0
	}
	tree := newTree(entryName())
	cmdArgs, profile, leadingJSON, err := parseGlobals(tree.root.PersistentFlags(), args)
	if err != nil {
		return report(args, err)
	}
	if profile != "" {
		if err := paths.SetProfile(profile); err != nil {
			return report(args, usageError(err.Error()))
		}
	}
	globalJSON = leadingJSON

	if releaseinfo.Print(os.Stdout, "unic", "cli", cmdArgs, 0) {
		return 0
	}
	if len(cmdArgs) < 1 {
		fmt.Fprint(os.Stderr, usageText())
		return 2
	}

	return tree.execute(args, cmdArgs)
}

func runBusiness(args []string, l leaf, left []string, run handler) int {
	if requiresInitialization(l.Name) {
		dir, err := paths.CanonicalDir()
		if err != nil {
			return report(args, err)
		}
		if err = climigration.Required(dir); err != nil {
			return report(args, err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var c *api.Client
	if l.Requirement == reqLocal {
		socket, err := paths.ResolveSocket()
		if err != nil {
			return report(args, err)
		}
		c = deniedClient(socket)
	} else {
		dir, err := paths.Dir()
		if err != nil {
			return report(args, err)
		}
		socket, err := paths.Socket()
		if err != nil {
			return report(args, err)
		}
		current = newSession(dir, socket)
		c = current.client
	}
	err := run(ctx, c, left)
	code := 0
	if err != nil {
		code = report(args, err)
	}
	// Cleanup has its own context and runs after command output is complete.
	if cleanup := current.Release(); cleanup != nil {
		fmt.Fprintln(os.Stderr, errorLine("cleanup: "+cleanup.Error()))
		if code == 0 {
			code = exitCleanup
		}
	}
	return code
}

func requiresInitialization(leafName string) bool {
	if leafName == "help" || strings.HasSuffix(leafName, " help") {
		return false
	}
	switch leafName {
	case "init", "migrate", "doctor", "completion",
		"profile", "profile list", "profile path",
		"daemon status", "daemon stop", "daemon logs",
		"service enable", "service status", "service disable",
		"config path", "dev logs export":
		return false
	}
	return true
}

func showHelp(left []string) error {
	if len(left) == 1 && left[0] == "--json" {
		return writeCatalog(os.Stdout)
	}
	if len(left) == 1 && left[0] == "exit-codes" {
		fmt.Print(helpExitCodesText)
		return nil
	}
	if len(left) >= 1 {
		topic := strings.Join(left, " ")
		if to, ok := firstWord[topic]; ok {
			topic = to
		}
		if text, ok := helpForCommand(topic); ok {
			fmt.Print(text)
			return nil
		}
		return usageError(fmt.Sprintf("unknown help topic %q (try `unic help`)", topic))
	}
	fmt.Print(usageText())
	return nil
}

func report(args []string, err error) int {
	var silent *silentExitError
	if errors.As(err, &silent) {
		return silent.code
	}
	var required *climigration.RequiredError
	if errors.As(err, &required) {
		asJSON := jsonRequested(args)
		if asJSON {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]string{
				"error":              required.Error(),
				"reason":             "migration_required",
				"next_command":       "unic init",
				"initialize_command": "unic init --json",
				"migrate_command":    "unic migrate",
			})
		} else {
			fmt.Fprintln(os.Stderr, errorLine(required.Error()))
		}
		return exitMigrationRequired
	}
	asJSON := jsonRequested(args)
	var uerr *usageErr
	if errors.As(err, &uerr) {
		if asJSON {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"error": uerr.Error(), "reason": "invalid_argument"})
		} else {
			fmt.Fprintln(os.Stderr, errorLine(uerr.Error()))
		}
		return 2
	}
	// Acquisition failures are not HTTP failures; print the cause alone.
	var acquire *acquireError
	if errors.As(err, &acquire) {
		err = acquire
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && acquire == nil {
		err = urlErr.Err
	}
	if asJSON {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"error": err.Error(), "reason": api.ReasonOf(err)})
	} else {
		fmt.Fprintln(os.Stderr, errorLine(err.Error()))
	}
	var incomplete *incompleteError
	if errors.As(err, &incomplete) {
		return exitIncomplete
	}
	return 1
}

func jsonRequested(args []string) bool {
	if globalJSON {
		return true
	}
	for _, arg := range args {
		if arg == "--json" || arg == "-json" || arg == "--json=true" || arg == "-json=true" {
			return true
		}
	}
	return false
}
