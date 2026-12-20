package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	flag "github.com/spf13/pflag"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/webtransfer"

	"golang.org/x/term"
)

// copyToTerminal asks the terminal attached to stderr to copy value through
// an OSC 52 escape sequence, so it works seamlessly over SSH and headless shells
// without requiring a local display server or polluting stdout.
func copyToTerminal(value string) error {
	return writeOSC52(os.Stderr, term.IsTerminal(int(os.Stderr.Fd())), value)
}

func writeOSC52(w io.Writer, isTTY bool, value string) error {
	if !isTTY {
		return errors.New("cannot copy because stderr is not connected to a terminal")
	}
	seq := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(value)) + "\x07"
	if _, err := io.WriteString(w, seq); err != nil {
		return fmt.Errorf("failed to write OSC 52 clipboard sequence: %w", err)
	}
	return nil
}

// recvWaitOutcome is the JSON output of `unic recv --wait --json`.
type recvWaitOutcome struct {
	HistoryID    string   `json:"history_id"`
	Kind         string   `json:"kind"`
	FromDevice   string   `json:"from_device,omitempty"`
	FromName     string   `json:"from_name,omitempty"`
	Text         *string  `json:"text,omitempty"`
	Paths        []string `json:"paths,omitempty"`
	BytesWritten int64    `json:"bytes_written,omitempty"`
	Outcome      string   `json:"outcome"`
}

// recvTransferOutcome wraps api.ReceiveResult when --out exports files in JSON mode.
type recvTransferOutcome struct {
	Items         []api.ReceivedItem `json:"items"`
	ExportedPaths []string           `json:"exported_paths,omitempty"`
}

// runReceive is `unic recv`.
// Modes:
//   - `unic recv [list] [--json]` / `show` / `dismiss`: transient received items
//   - `unic recv --wait|-w|wait [flags]`: wait for the next incoming synced item
//   - `unic recv <code|link> [-o DIR|-] [--json]`: pull a temporary transfer
func runReceive(ctx context.Context, c *api.Client, args []string) error {
	if len(args) == 0 {
		return runReceived(ctx, c, args)
	}
	if isRecvWaitInvocation(args) {
		rest := args
		if rest[0] == "wait" {
			rest = rest[1:]
		}
		return runReceiveWait(ctx, c, rest)
	}
	switch args[0] {
	case "list", "show", "dismiss", "--json":
		return runReceived(ctx, c, args)
	}
	return runReceiveTransfer(ctx, c, args)
}

func isRecvWaitInvocation(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == "wait" {
		return true
	}
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-w" || a == "--wait" || a == "--wait=true" || a == "-w=true" {
			return true
		}
	}
	return false
}

func runReceiveTransfer(ctx context.Context, c *api.Client, args []string) error {
	fs := flag.NewFlagSet("recv", flag.ContinueOnError)

	asJSON, target, copyFlag := recvFlags(fs)
	pos, err := parse(fs, args)
	outTarget, copyResult := *target, *copyFlag
	if err != nil {
		return usageError(err.Error() + "\n\n" + formatUsageLine(recvUsage))
	}
	if *asJSON && outTarget == "-" {
		return usageError("--json cannot be combined with --out -")
	}
	if copyResult && !term.IsTerminal(int(os.Stderr.Fd())) {
		return errors.New("cannot copy because stderr is not connected to a terminal")
	}
	source := strings.Join(pos, "")
	// Reject a source that cannot be a code or link before any request acquires a service.
	if _, msg := webtransfer.SourceProblem(source); msg != "" {
		return errors.New(msg)
	}

	var prevTopID string
	if outTarget != "" {
		if page, qerr := c.QueryHistory(ctx, api.HistoryQuery{Limit: 1}); qerr == nil && len(page.Items) > 0 {
			prevTopID = page.Items[0].ID
		}
	}

	out, err := c.Receive(ctx, api.ReceiveInput{Source: source})
	if err != nil {
		return err
	}

	// If --out is provided and non-text items were received, export or stream them immediately.
	if outTarget != "" && hasNonTextItems(out.Items) {
		if outTarget == "-" {
			if copyResult {
				return errors.New("--copy cannot be combined with --out - for image or file content because no file path is produced")
			}
			page, qerr := c.QueryHistory(ctx, api.HistoryQuery{Limit: 1})
			if qerr != nil || len(page.Items) == 0 || page.Items[0].ID == prevTopID {
				return fmt.Errorf("received content was stored, but its history record could not be located for export")
			}
			item := page.Items[0]
			part := firstBinaryPart(item)
			return c.CopyHistoryContent(ctx, item.ID, part, os.Stdout)
		}
		page, qerr := c.QueryHistory(ctx, api.HistoryQuery{Limit: 1})
		if qerr != nil || len(page.Items) == 0 || page.Items[0].ID == prevTopID {
			return fmt.Errorf("received content was stored, but its history record could not be located for export")
		}
		item := page.Items[0]
		absDir, err := filepath.Abs(outTarget)
		if err != nil {
			return err
		}
		names, err := c.ExportHistory(ctx, item.ID, absDir)
		if err != nil {
			return err
		}
		paths := make([]string, 0, len(names))
		for _, n := range names {
			paths = append(paths, filepath.Join(absDir, n))
		}
		if copyResult {
			if err := copyToTerminal(strings.Join(paths, "\n")); err != nil {
				return err
			}
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(recvTransferOutcome{Items: out.Items, ExportedPaths: paths})
		}
		for _, p := range paths {
			fmt.Println(p)
		}
		return nil
	}

	if copyResult {
		var texts []string
		for _, it := range out.Items {
			if it.Kind == "text" {
				texts = append(texts, it.Text)
			}
		}
		if len(texts) == 0 {
			return errors.New("--copy for non-text transfer items requires --out DIR so a file path can be copied")
		}
		if err := copyToTerminal(strings.Join(texts, "\n")); err != nil {
			return err
		}
	}

	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	for _, it := range out.Items {
		if it.Kind == "text" {
			fmt.Println(it.Text)
			continue
		}
		fmt.Fprintf(os.Stderr, "received %s %s (%d bytes)\n", it.Kind, it.Name, it.Size)
	}
	fmt.Fprintln(os.Stderr, "stored in history; see `unic history list` and `unic recv list`")
	return nil
}

func hasNonTextItems(items []api.ReceivedItem) bool {
	for _, it := range items {
		if it.Kind != "text" {
			return true
		}
	}
	return false
}

var receiveKinds = []string{"text", "image", "file", "files"}

func parseRecvType(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "files" {
		value = "file"
	}
	if value == "" || slices.Contains(receiveKinds, value) {
		return value, nil
	}
	return "", usageError(fmt.Sprintf("invalid --type %q (choose text, image, or file)", raw))
}

func matchesRecvType(itemKind, wantType string) bool {
	if wantType == "" {
		return true
	}
	switch wantType {
	case "text":
		return itemKind == "text"
	case "image":
		return itemKind == "image"
	case "file":
		return itemKind == "files" || itemKind == "directory"
	default:
		return false
	}
}

func parseWaitTimeout(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if secs <= 0 {
			return 0, usageError(fmt.Sprintf("invalid --timeout %q: must be > 0", raw))
		}
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, usageError(fmt.Sprintf("invalid --timeout %q (use e.g. 30s, 2m, or 30)", raw))
	}
	return d, nil
}

func runReceiveWait(ctx context.Context, c *api.Client, args []string) error {
	fs := flag.NewFlagSet("recv --wait", flag.ContinueOnError)

	opts := recvWaitFlags(fs)

	pos, err := parse(fs, args)
	if err != nil || len(pos) != 0 {
		if err != nil {
			return usageError(err.Error() + "\n\n" + formatUsageLine(recvUsage))
		}
		return usageError("unic recv --wait does not accept positional arguments\n\n" + formatUsageLine(recvUsage))
	}
	wantType, err := parseRecvType(*opts.kindRaw)
	if err != nil {
		return err
	}
	waitTimeout, err := parseWaitTimeout(*opts.timeoutRaw)
	if err != nil {
		return err
	}
	if *opts.asJSON && (*opts.outTarget) == "-" {
		return usageError("--json cannot be combined with --out -")
	}
	if (*opts.copyResult) && (*opts.outTarget) == "-" && (wantType == "file" || wantType == "image") {
		return usageError("--copy cannot be combined with --out - for image or file content because no file path is produced")
	}
	if (*opts.copyResult) && !term.IsTerminal(int(os.Stderr.Fd())) {
		return errors.New("cannot copy because stderr is not connected to a terminal")
	}

	var outDir string
	if (*opts.outTarget) != "-" {
		dir := (*opts.outTarget)
		if dir == "" {
			dir, err = os.Getwd()
			if err != nil {
				return fmt.Errorf("resolve working directory: %w", err)
			}
		}
		outDir, err = filepath.Abs(dir)
		if err != nil {
			return err
		}
		if st, serr := os.Stat(outDir); serr == nil && !st.IsDir() {
			return fmt.Errorf("--out path is not a directory: %s", outDir)
		}
	}

	var fromID string
	if *opts.fromRef != "" {
		fromID, err = resolveDevice(ctx, c, *opts.fromRef)
		if err != nil {
			return err
		}
	}

	wctx := ctx
	var cancel context.CancelFunc
	if waitTimeout > 0 {
		wctx, cancel = context.WithTimeout(ctx, waitTimeout)
		defer cancel()
	}

	// Subscribe to daemon events before waiting so no incoming item is missed.
	evCtx, stopEv := context.WithCancel(wctx)
	defer stopEv()

	evCh := make(chan api.Event, 64)
	evErrCh := make(chan error, 1)
	go func() {
		evErrCh <- c.Events(evCtx, func(ev api.Event) {
			select {
			case evCh <- ev:
			case <-evCtx.Done():
			}
		})
	}()

	waitLabel := "Waiting for incoming clipboard (Ctrl-C to stop)..."
	if wantType != "" {
		waitLabel = fmt.Sprintf("Waiting for incoming %s (Ctrl-C to stop)...", wantType)
	}
	prog := newProgressLine(errTTY && !*opts.asJSON, waitLabel)
	defer prog.Clear()
	if !*opts.asJSON && !errTTY {
		fmt.Fprintln(os.Stderr, waitLabel)
	}

	seenHistory := map[string]bool{}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

	for {
		select {
		case <-wctx.Done():
			prog.Clear()
			if ctx.Err() != nil {
				if !*opts.asJSON {
					fmt.Fprintln(os.Stderr, "Stopped")
				}
				return nil
			}
			return &incompleteError{"timed out waiting for incoming clipboard"}

		case err := <-evErrCh:
			prog.Clear()
			if ctx.Err() != nil {
				if !*opts.asJSON {
					fmt.Fprintln(os.Stderr, "Stopped")
				}
				return nil
			}
			if wctx.Err() != nil {
				return &incompleteError{"timed out waiting for incoming clipboard"}
			}
			var acquire *acquireError
			if errors.As(err, &acquire) || errors.Is(err, api.ErrNoDaemon) {
				return err
			}
			return &incompleteError{"the service stopped or was replaced; the event stream ended"}

		case <-tick.C:
			prog.Update("", 0, 0)

		case ev := <-evCh:
			switch ev.Kind {
			case "operations":
				updateReceiveProgress(wctx, c, prog, fromID)
			case "history":
				id := strings.TrimSpace(ev.Info)
				if id == "" || seenHistory[id] {
					continue
				}
				seenHistory[id] = true
				item, gerr := c.GetHistory(wctx, id)
				if gerr != nil {
					continue
				}
				if item.Origin != "remote_device" && (fromID != "" || item.Origin != "external") {
					continue
				}
				if fromID != "" && item.DeviceID != fromID {
					continue
				}
				if !matchesRecvType(item.Kind, wantType) {
					continue
				}
				prog.Clear()
				stopEv()
				return materializeReceivedItem(ctx, c, item, (*opts.outTarget), outDir, (*opts.copyResult), *opts.asJSON)
			}
		}
	}
}

func updateReceiveProgress(ctx context.Context, c *api.Client, prog *progressLine, fromID string) {
	if !prog.interactive {
		return
	}
	ops, err := c.Operations(ctx, api.OperationsFilter{Active: true})
	if err != nil {
		return
	}
	var recvd, total int64
	for _, op := range ops {
		if op.Kind != engineapi.OperationReceive || op.Receive == nil {
			continue
		}
		if fromID != "" && string(op.Receive.PeerID) != fromID {
			continue
		}
		if op.Receive.Progress.TotalBytes > 0 {
			recvd += min(op.Receive.Progress.BytesReceived, op.Receive.Progress.TotalBytes)
			total += op.Receive.Progress.TotalBytes
		}
	}
	if total > 0 {
		prog.Update("Receiving...", recvd, total)
	}
}

func materializeReceivedItem(ctx context.Context, c *api.Client, item api.HistoryItem, outTarget, outDir string, copyResult, asJSON bool) error {
	if item.Kind == "text" {
		part := firstTextPart(item)
		var buf bytes.Buffer
		if err := c.CopyHistoryContent(ctx, item.ID, part, &buf); err != nil {
			return err
		}
		text := buf.String()
		if copyResult {
			if err := copyToTerminal(text); err != nil {
				return err
			}
		}
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(recvWaitOutcome{
				HistoryID:    item.ID,
				Kind:         item.Kind,
				FromDevice:   item.DeviceID,
				FromName:     item.DeviceName,
				Text:         &text,
				BytesWritten: int64(len(text)),
				Outcome:      "received",
			})
		}
		_, err := io.WriteString(os.Stdout, text)
		if err == nil && outTTY && !strings.HasSuffix(text, "\n") {
			_, err = fmt.Fprintln(os.Stdout)
		}
		return err
	}

	if outTarget == "-" {
		if copyResult {
			return errors.New("--copy cannot be combined with --out - for image or file content because no file path is produced")
		}
		part := firstBinaryPart(item)
		return c.CopyHistoryContent(ctx, item.ID, part, os.Stdout)
	}

	names, err := c.ExportHistory(ctx, item.ID, outDir)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(names))
	var totalBytes int64
	for _, name := range names {
		full := filepath.Join(outDir, name)
		paths = append(paths, full)
		if st, serr := os.Stat(full); serr == nil {
			totalBytes += st.Size()
		}
	}
	if copyResult {
		if err := copyToTerminal(strings.Join(paths, "\n")); err != nil {
			return err
		}
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(recvWaitOutcome{
			HistoryID:    item.ID,
			Kind:         item.Kind,
			FromDevice:   item.DeviceID,
			FromName:     item.DeviceName,
			Paths:        paths,
			BytesWritten: totalBytes,
			Outcome:      "received",
		})
	}
	for _, p := range paths {
		fmt.Println(p)
	}
	return nil
}

func firstTextPart(item api.HistoryItem) int {
	for i, p := range item.Parts {
		if p.MIME == "text/plain" || strings.HasPrefix(p.MIME, "text/") {
			return i
		}
	}
	return 0
}

func firstBinaryPart(item api.HistoryItem) int {
	for i, p := range item.Parts {
		if p.Kind == "file" || strings.HasPrefix(p.MIME, "image/") {
			return i
		}
	}
	return 0
}

func runReceived(ctx context.Context, c *api.Client, args []string) error {
	if len(args) == 0 || args[0] == "list" || args[0] == "--json" {
		asJSON := globalJSON
		rest := args
		if len(rest) > 0 && rest[0] == "list" {
			rest = rest[1:]
		}
		for _, a := range rest {
			if a == "--json" {
				asJSON = true
			} else {
				return usageError("usage: unic recv [list] [--json]")
			}
		}
		v, e := c.Received(ctx)
		if e != nil {
			return e
		}
		if asJSON || !outTTY {
			return json.NewEncoder(os.Stdout).Encode(v)
		}
		if len(v) == 0 {
			fmt.Fprintln(os.Stderr, "no transient received items")
			return nil
		}
		for _, it := range v {
			src := string(it.PeerID)
			if src == "" && it.ChannelID != "" {
				src = "channel:" + it.ChannelID
			}
			if src == "" {
				src = "external"
			}
			exp := ""
			if it.ExpiresAtMs > 0 {
				exp = "  expires " + time.UnixMilli(it.ExpiresAtMs).Format("15:04:05")
			}
			fmt.Printf("%s  %s  from=%s  parts=%d%s\n", it.ReceiptID, size(it.Content.TotalSize), src, len(it.Content.Parts), exp)
		}
		return nil
	}
	switch args[0] {
	case "show":
		if len(args) < 2 || len(args) > 3 {
			return usageError("usage: unic recv show ID [PART]")
		}
		part := 0
		if len(args) == 3 {
			v, e := strconv.Atoi(args[2])
			if e != nil || v < 0 {
				return usageError("invalid part")
			}
			part = v
		}
		return c.CopyReceivedContent(ctx, args[1], part, os.Stdout)
	case "dismiss":
		if len(args) != 2 {
			return usageError("usage: unic recv dismiss ID")
		}
		return c.DismissReceived(ctx, args[1])
	}
	return usageError("usage: unic recv list|show|dismiss")
}

func recvFlags(fs *flag.FlagSet) (*bool, *string, *bool) {
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	var outTarget string
	fs.StringVar(&outTarget, "out", "", "save received files/images to DIR or stream to stdout (-)")
	fs.StringVarP(&outTarget, "o", "o", "", "save received files/images to DIR or stream to stdout (-)")
	var copyResult bool
	fs.BoolVar(&copyResult, "copy", false, "copy the result to the terminal clipboard via OSC 52")
	fs.BoolVarP(&copyResult, "c", "c", false, "copy the result to the terminal clipboard via OSC 52")
	return asJSON, &outTarget, &copyResult
}

type recvWaitOptions struct {
	waitFlag   *bool
	kindRaw    *string
	fromRef    *string
	outTarget  *string
	copyResult *bool
	timeoutRaw *string
	asJSON     *bool
}

func recvWaitFlags(fs *flag.FlagSet) recvWaitOptions {
	var waitFlag bool
	fs.BoolVar(&waitFlag, "wait", true, "wait for next incoming synced item")
	fs.BoolVarP(&waitFlag, "w", "w", true, "wait for next incoming synced item")
	kindRaw := fs.String("type", "", "filter by content type: text, image, or file")
	fromRef := fs.String("from", "", "filter by source paired device ID or name")
	var outTarget string
	fs.StringVar(&outTarget, "out", "", "output directory for files/images, or '-' for stdout (defaults to current directory)")
	fs.StringVarP(&outTarget, "o", "o", "", "output directory for files/images, or '-' for stdout (defaults to current directory)")
	var copyResult bool
	fs.BoolVar(&copyResult, "copy", false, "copy the result to the terminal clipboard via OSC 52")
	fs.BoolVarP(&copyResult, "c", "c", false, "copy the result to the terminal clipboard via OSC 52")
	timeoutRaw := fs.String("timeout", "", "maximum time to wait (e.g. 30s, 2m)")
	asJSON := fs.Bool("json", globalJSON, "output JSON")
	return recvWaitOptions{&waitFlag, kindRaw, fromRef, &outTarget, &copyResult, timeoutRaw, asJSON}
}
