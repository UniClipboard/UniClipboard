package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	flag "github.com/spf13/pflag"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// stringSliceFlag collects repeatable (and optionally comma-separated) flag values.
type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

// resolveDevice maps a device ID or exact name to a paired device ID.
func resolveDevice(ctx context.Context, c *api.Client, ref string) (string, error) {
	st, err := c.Status(ctx)
	if err != nil {
		return "", err
	}
	return resolveDeviceFromPeers(st.Peers, ref)
}

func resolveDeviceFromPeers(peers []api.PeerStatus, ref string) (string, error) {
	var hit []string
	for _, p := range peers {
		if p.ID == ref {
			return p.ID, nil
		}
		if p.Name == ref {
			hit = append(hit, p.ID)
		}
	}
	switch len(hit) {
	case 1:
		return hit[0], nil
	case 0:
		return "", fmt.Errorf("no paired device %q (see `unic device list`)", ref)
	}
	return "", fmt.Errorf("%d paired devices are named %q; use the ID from `unic device list`", len(hit), ref)
}

func parseConnectTimeout(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if secs < 0 {
			return 0, fmt.Errorf("invalid --connect-timeout %q: must be >= 0", raw)
		}
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid --connect-timeout %q (use e.g. 15s, 15, or 0)", raw)
	}
	return d, nil
}

func looksLikePath(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "\r\n") || strings.Contains(raw, "://") {
		return false
	}
	return filepath.IsAbs(raw) ||
		strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../") ||
		strings.HasPrefix(raw, `.\`) || strings.HasPrefix(raw, `..\`) ||
		strings.HasPrefix(raw, "~/")
}

func inspectSendFile(p string) (clip.File, bool, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return clip.File{}, false, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return clip.File{}, false, err
	}
	if !st.Mode().IsRegular() && !st.IsDir() {
		return clip.File{}, false, fmt.Errorf("send requires regular files or directories: %s", p)
	}
	if st.Mode().IsRegular() {
		f, err := os.Open(abs)
		if err != nil {
			return clip.File{}, false, fmt.Errorf("file is not readable: %w", err)
		}
		_ = f.Close()
	}
	size := st.Size()
	if st.IsDir() {
		size = 0
	}
	return clip.File{Name: st.Name(), Path: abs, Size: size, Directory: st.IsDir()}, st.IsDir(), nil
}

func buildFilesSnapshot(paths []string) (clip.Snapshot, bool, error) {
	var s clip.Snapshot
	seen := map[string]bool{}
	hasDir := false
	for _, p := range paths {
		cf, isDir, err := inspectSendFile(p)
		if err != nil {
			return clip.Snapshot{}, false, err
		}
		if seen[cf.Path] {
			continue
		}
		seen[cf.Path] = true
		hasDir = hasDir || isDir
		s.Files = append(s.Files, cf)
	}
	if len(s.Files) == 0 {
		return clip.Snapshot{}, false, usageError("no file paths provided")
	}
	return s, hasDir, nil
}

func readStdinText(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, (64<<20)+1))
	if err != nil {
		return "", err
	}
	if len(b) > 64<<20 {
		return "", fmt.Errorf("stdin exceeds 64 MiB")
	}
	if !utf8.Valid(b) {
		return "", fmt.Errorf("stdin does not contain valid UTF-8")
	}
	text := string(b)
	// Trim a single trailing newline so `echo hello | unic send` matches `unic send hello`.
	if strings.HasSuffix(text, "\n") {
		text = strings.TrimSuffix(text, "\n")
		text = strings.TrimSuffix(text, "\r")
	}
	if text == "" {
		return "", fmt.Errorf("empty input — nothing to send")
	}
	return text, nil
}

func readFilePathsFromReader(r io.Reader) ([]string, error) {
	b, err := io.ReadAll(io.LimitReader(r, 4<<20))
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("stdin file paths must be valid UTF-8")
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		return nil, usageError("no file paths provided on stdin")
	}
	return out, nil
}

func classifySendSnapshot(pos []string, forceFile, forceText bool, pngPath string, stdin io.Reader, stdinTTY bool) (clip.Snapshot, bool, error) {
	var s clip.Snapshot
	switch {
	case pngPath != "":
		if forceFile || forceText || len(pos) != 0 {
			return s, false, usageError("use either --png, -f/--file, --text, or --resend")
		}
		data, err := os.ReadFile(pngPath)
		if err != nil {
			return s, false, err
		}
		s.Parts = []clip.Part{{Format: clip.PNG, Data: data}}
		return s, false, nil

	case forceFile:
		if forceText {
			return s, false, usageError("--file and --text cannot be combined")
		}
		paths := pos
		if len(paths) == 0 {
			if stdinTTY {
				return s, false, usageError("send -f requires one or more file paths, or pipe paths via stdin")
			}
			var err error
			paths, err = readFilePathsFromReader(stdin)
			if err != nil {
				return s, false, err
			}
		}
		return buildFilesSnapshot(paths)

	case forceText:
		var text string
		if len(pos) > 0 {
			text = strings.Join(pos, " ")
		} else {
			var err error
			text, err = readStdinText(stdin)
			if err != nil {
				return s, false, err
			}
		}
		if text == "" {
			return s, false, fmt.Errorf("empty input — nothing to send")
		}
		s.Parts = []clip.Part{{Format: clip.Text, Data: []byte(text)}}
		return s, false, nil

	default:
		// Automatic mode: a single positional arg that names an existing file or
		// directory is sent as a file; a missing path-like arg fails clearly
		// instead of silently sending a typo as text.
		if len(pos) == 1 {
			_, err := os.Stat(pos[0])
			switch {
			case err == nil:
				return buildFilesSnapshot(pos)
			case errors.Is(err, os.ErrNotExist) && looksLikePath(pos[0]):
				return s, false, fmt.Errorf("path does not exist: %s (use --text to send it as literal text)", pos[0])
			}
		}
		var text string
		if len(pos) > 0 {
			text = strings.Join(pos, " ")
		} else {
			var err error
			text, err = readStdinText(stdin)
			if err != nil {
				return s, false, err
			}
		}
		if text == "" {
			return s, false, fmt.Errorf("empty input — nothing to send")
		}
		s.Parts = []clip.Part{{Format: clip.Text, Data: []byte(text)}}
		return s, false, nil
	}
}

func runSubmit(ctx context.Context, c *api.Client, args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)

	opts := sendFlags(fs)

	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error() + "\n\n" + formatUsageLine(sendUsage))
	}

	// Validate flag combinations before acquiring the service.
	hasConnectTimeout := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "connect-timeout" {
			hasConnectTimeout = true
		}
	})
	var connectTimeout time.Duration
	if hasConnectTimeout {
		connectTimeout, err = parseConnectTimeout(*opts.connectTimeoutRaw)
		if err != nil {
			return usageError(err.Error())
		}
	}

	wizard := *opts.interactive || (len(args) == 0 && !*opts.asJSON && sendTerminal())
	if wizard && (!sendTerminal() || *opts.asJSON) {
		return usageError("interactive send requires a terminal on stdin and stderr without --json")
	}
	if wizard && fs.Changed("to") {
		return usageError("choose destinations interactively or use --to without -i")
	}
	if wizard && *opts.files && *opts.forceText {
		return usageError("--file and --text cannot be combined")
	}
	if wizard && *opts.resend == "" && *opts.png == "" && len(pos) == 0 {
		pos, err = chooseSendInput(ctx, c, opts)
		if err != nil {
			return err
		}
	}

	if *opts.resend != "" {
		if (*opts.files) || *opts.forceText || *opts.png != "" || len(pos) != 0 {
			return usageError("--resend cannot be combined with positional input, -f/--file, --text, or --png")
		}
		if !wizard && len((*opts.toTargets)) == 0 {
			(*opts.toTargets) = stringSliceFlag{"all"}
		}
	}

	// Check for `all` combined with specific devices.
	sendAll := false
	for _, t := range *opts.toTargets {
		if t == "all" {
			sendAll = true
		}
	}
	if sendAll && len((*opts.toTargets)) > 1 {
		return usageError("--to all cannot be combined with specific devices")
	}

	if !wizard && len((*opts.toTargets)) == 0 && *opts.request != "" {
		return usageError("--request-id applies only with --to or --resend")
	}
	if !wizard && len((*opts.toTargets)) == 0 && hasConnectTimeout {
		return usageError("--connect-timeout applies only with --to or --resend")
	}

	var s clip.Snapshot
	var hasDirectory bool
	if *opts.resend == "" {
		s, hasDirectory, err = classifySendSnapshot(pos, (*opts.files), *opts.forceText, *opts.png, os.Stdin, isTerminalFile(os.Stdin))
		if err != nil {
			return err
		}
	}
	if wizard {
		allowCode := !hasDirectory && *opts.resend == "" && *opts.request == "" && !hasConnectTimeout
		*opts.toTargets, err = chooseSendTargets(ctx, c, allowCode)
		if err != nil {
			return err
		}
		sendAll = len(*opts.toTargets) == 1 && (*opts.toTargets)[0] == "all"
	}
	if len((*opts.toTargets)) == 0 && hasDirectory {
		return fmt.Errorf("directory send requires --to all or a paired device")
	}
	if len((*opts.toTargets)) == 0 {
		return runTemporaryTransfer(ctx, c, s, *opts.asJSON)
	}

	if *opts.request == "" {
		*opts.request = rand.Text()
	}
	// Print the key before the request so a caller can query an interrupted submission.
	fmt.Fprintln(os.Stderr, "request_id="+*opts.request)

	prog := newSendProgress(errTTY && !*opts.asJSON)
	stop := prog.Animate()
	defer stop()
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	peerNames := make(map[string]string, len(st.Peers))
	for _, p := range st.Peers {
		peerNames[p.ID] = p.Name
	}

	var devices []string
	if wizard && !sendAll {
		// Menu choices already hold stable IDs. Never resolve a removed ID as another device's name.
		devices = *opts.toTargets
	} else if !sendAll {
		seen := map[string]bool{}
		for _, ref := range *opts.toTargets {
			id, err := resolveDeviceFromPeers(st.Peers, ref)
			if err != nil {
				return err
			}
			if !seen[id] {
				seen[id] = true
				devices = append(devices, id)
			}
		}
	}

	if hasConnectTimeout {
		if connectTimeout > 0 {
			if err := waitForSendTargets(ctx, c, devices, connectTimeout); err != nil {
				return err
			}
		}
	} else {
		connectOpportunityFor(ctx, c, devices, !prog.interactive)
	}

	var input api.SubmitInput
	if *opts.resend != "" {
		h := &hist{c: c, io: historyIO{in: os.Stdin, out: os.Stdout, err: os.Stderr}}
		item, err := h.resolve(ctx, *opts.resend)
		if err != nil {
			return err
		}
		input = api.SubmitInput{HistoryID: item.ID, RequestID: *opts.request, DeviceIDs: devices, Async: true}
	} else {
		input = api.SubmitInput{Async: hasDirectory, RequestID: *opts.request, Snapshot: s, DeviceIDs: devices}
	}

	out, err := c.Submit(ctx, input)
	if err != nil {
		return err
	}
	if out.Phase == engineapi.SubmissionProcessing {
		out, err = c.WaitSubmission(ctx, *opts.request, func(stage string) {
			if !prog.interactive && stage != "" {
				fmt.Fprintln(os.Stderr, stage)
			}
		})
		if err != nil {
			return err
		}
	}
	// The submission is committed once. Only this command's own operation is observed.
	outcome, op, err := awaitSendWithProgress(ctx, c, out.OperationID, prog)
	stop()
	if err != nil {
		return err
	}
	if *opts.asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(submitReport{Submission: out, Send: sendReport{Outcome: outcome, Operation: op}}); err != nil {
			return err
		}
	} else {
		fmt.Printf("request_id=%s history_id=%s phase=%s sync=%s send=%s\n", out.RequestID, out.HistoryID, out.Phase, out.SyncDisposition, outcome)
		renderSendTargets(op, peerNames)
	}
	return sendIncomplete(outcome, *opts.request)
}

// submitReport keeps local commit and network outcome as separate fields.
type submitReport struct {
	Submission engine.SubmissionResult `json:"submission"`
	Send       sendReport              `json:"send"`
}
type sendReport struct {
	Outcome   string            `json:"outcome"`
	Operation *engine.Operation `json:"operation,omitempty"`
}

// runTemporaryTransfer offers the content to one receiver that has the code or the
// link, and waits until it is delivered, fails or expires.
func runTemporaryTransfer(ctx context.Context, c *api.Client, s clip.Snapshot, asJSON bool) error {
	stop := newSendProgress(errTTY && !asJSON).Animate()
	t, err := c.StartTransfer(ctx, api.StartTransferInput{Snapshot: s})
	stop()
	if err != nil {
		return err
	}
	wait := &spinner{stop: make(chan struct{})}
	if asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(t); err != nil { // the first line carries the link and the code
			return err
		}
	} else {
		if t.Code != "" {
			fmt.Printf("Code: %s\n", style(outTTY, sBold, strings.Replace(t.Code, "-", " ", 1)))
		}
		fmt.Printf("Link: %s\n", t.Link)
		note("On the other device run: unic recv <code or link>")
		wait = startSpinner(fmt.Sprintf("Waiting for a receiver until %s (Ctrl+C cancels)", time.UnixMilli(t.ExpiresAtMs).Format("15:04:05")))
	}
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = c.CancelTransfer(cctx, t.ID)
			cancel()
			return &incompleteError{"cancelled; nothing was delivered"}
		case <-time.After(500 * time.Millisecond):
		}
		cur, err := c.Transfer(ctx, t.ID)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			return err
		}
		switch cur.State {
		case api.TransferWaiting, api.TransferSending:
			continue
		case api.TransferDelivered:
			if asJSON {
				return json.NewEncoder(os.Stdout).Encode(cur)
			}
			wait.Stop()
			fmt.Fprintln(os.Stderr, style(errTTY, sOK, "✓")+" delivered")
			return nil
		}
		if asJSON {
			_ = json.NewEncoder(os.Stdout).Encode(cur)
		}
		reason := cur.State
		if cur.Reason != "" {
			reason += ": " + cur.Reason
		}
		return &incompleteError{"not delivered (" + reason + ")"}
	}
}

type sendOptions struct {
	interactive       *bool
	request           *string
	files             *bool
	forceText         *bool
	png               *string
	resend            *string
	asJSON            *bool
	toTargets         *stringSliceFlag
	connectTimeoutRaw *string
}

func sendFlags(fs *flag.FlagSet) sendOptions {
	var interactive bool
	fs.BoolVarP(&interactive, "i", "i", false, "choose the destination interactively")
	fs.BoolVar(&interactive, "interactive", false, "choose the destination interactively")
	request := fs.String("request-id", "", "idempotency key")
	var files bool
	fs.BoolVarP(&files, "f", "f", false, "submit files")
	fs.BoolVar(&files, "file", false, "submit files")
	forceText := fs.Bool("text", false, "force positional input to be sent as text")
	png := fs.String("png", "", "submit a PNG representation")
	resend := fs.String("resend", "", "re-send an existing history entry by ID or @N")
	asJSON := fs.Bool("json", globalJSON, "print commit and network result")
	var toTargets stringSliceFlag
	fs.Var(&toTargets, "to", "all, or paired device ID/name (repeatable); omit for temporary transfer")
	connectTimeoutRaw := fs.String("connect-timeout", "", "wait up to DURATION for target devices before dispatch (e.g. 15s, 0 to skip)")
	return sendOptions{&interactive, request, &files, forceText, png, resend, asJSON, &toTargets, connectTimeoutRaw}
}
