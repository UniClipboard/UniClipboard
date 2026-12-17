package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"golang.org/x/term"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type pairingDecision int

const (
	decisionLater pairingDecision = iota
	decisionApprove
	decisionReject
)

func parsePairingArgs(args []string, usage string) (pos []string, backend string, noQR bool, err error) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--backend":
			i++
			if i >= len(args) || args[i] == "" || backend != "" {
				return nil, "", false, usageError(usage)
			}
			backend = args[i]
		case "--no-qr":
			noQR = true
		default:
			if strings.HasPrefix(args[i], "--backend=") {
				val := strings.TrimPrefix(args[i], "--backend=")
				if val == "" || backend != "" {
					return nil, "", false, usageError(usage)
				}
				backend = val
				continue
			}
			if strings.HasPrefix(args[i], "-") {
				return nil, "", false, usageError(usage)
			}
			pos = append(pos, args[i])
		}
	}
	return pos, backend, noQR, nil
}

func runPairCommand(ctx context.Context, c *api.Client, args []string) error {
	pos, backend, noQR, err := parsePairingArgs(args, "usage: unic pair [CODE|TICKET] [--backend INSTANCE] [--no-qr]")
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return runDeviceAddJoin(ctx, c, pos, backend)
	}
	if globalJSON || !isTerminalFile(os.Stdin) {
		return runDeviceAddInvite(ctx, c, backend, noQR)
	}

	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if len(st.Pending) > 0 {
		if len(st.Pending) == 1 {
			fmt.Fprintf(os.Stderr, "You have 1 pending pairing request from %q.\n", st.Pending[0].Name)
		} else {
			fmt.Fprintf(os.Stderr, "You have %d pending pairing requests.\n", len(st.Pending))
		}
		fmt.Fprintln(os.Stderr, "  [1] Review pending request(s) (default)")
		fmt.Fprintln(os.Stderr, "  [2] Show a new pairing code")
		fmt.Fprintln(os.Stderr, "  [3] Enter a code or ticket from another device")
		choice, err := promptChoice(ctx, "Choice [1]: ", []string{"1", "2", "3"}, "1")
		if err != nil {
			return err
		}
		switch choice {
		case "1":
			return runInteractiveApprove(ctx, c, nil)
		case "2":
			return runInteractiveInvite(ctx, c, backend, noQR)
		case "3":
			return promptAndJoin(ctx, c, backend)
		}
	}

	fmt.Fprintln(os.Stderr, "Pair a device:")
	fmt.Fprintln(os.Stderr, "  [1] Show a pairing code (default)")
	fmt.Fprintln(os.Stderr, "  [2] Enter a code or ticket from another device")
	choice, err := promptChoice(ctx, "Choice [1]: ", []string{"1", "2"}, "1")
	if err != nil {
		return err
	}
	switch choice {
	case "1":
		return runInteractiveInvite(ctx, c, backend, noQR)
	case "2":
		return promptAndJoin(ctx, c, backend)
	}
	return nil
}

func promptChoice(ctx context.Context, prompt string, valid []string, def string) (string, error) {
	for {
		fmt.Fprint(os.Stderr, prompt)
		line, err := readLineContext(ctx, os.Stdin)
		if ctx.Err() != nil || errors.Is(err, io.EOF) || (err == nil && !strings.HasSuffix(line, "\n")) {
			fmt.Fprintln(os.Stderr)
			return "", &incompleteError{"pairing cancelled"}
		}
		if err != nil {
			return "", fmt.Errorf("read pairing choice: %w", err)
		}
		v := strings.ToLower(strings.TrimSpace(line))
		if v == "" && def != "" {
			return def, nil
		}
		if v == "q" || v == "quit" {
			return "", &incompleteError{"pairing cancelled"}
		}
		for _, ok := range valid {
			if v == ok {
				return v, nil
			}
		}
		fmt.Fprintf(os.Stderr, "Enter one of [%s] or q to cancel.\n", strings.Join(valid, "/"))
	}
}

func promptAndJoin(ctx context.Context, c *api.Client, backend string) error {
	fmt.Fprint(os.Stderr, "Enter 6-digit code or unic-pair: ticket: ")
	line, err := readLineContext(ctx, os.Stdin)
	if ctx.Err() != nil || errors.Is(err, io.EOF) || (err == nil && !strings.HasSuffix(line, "\n")) {
		fmt.Fprintln(os.Stderr)
		return &incompleteError{"pairing cancelled"}
	}
	if err != nil {
		return fmt.Errorf("read pairing input: %w", err)
	}
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) == 0 {
		return &incompleteError{"pairing cancelled"}
	}
	return runDeviceAddJoin(ctx, c, fields, backend)
}

func runDeviceAddInvite(ctx context.Context, c *api.Client, backend string, noQR bool) error {
	if !globalJSON && isTerminalFile(os.Stdin) {
		return runInteractiveInvite(ctx, c, backend, noQR)
	}
	code, err := c.NewCodeVia(ctx, backend)
	if err != nil {
		return err
	}
	fmt.Printf("%s\n\nOn the other device, enter this code in the app or run `unic device add %s`.\n", code.Display(), strings.ReplaceAll(code.Code, "-", ""))
	fmt.Printf("Valid until %s, for one device. After it joins, run `%s device list` on this device to find its request.\nCompare the fingerprints and approve on both devices.\n", code.Expires().Format("15:04:05"), pairingCLI())
	return holdInvitation(ctx, c, code)
}

func runDeviceAddJoin(ctx context.Context, c *api.Client, args []string, backend string) error {
	digits := strings.ReplaceAll(strings.ReplaceAll(strings.Join(args, ""), "-", ""), " ", "")
	interactiveMode := !globalJSON && isTerminalFile(os.Stdin)

	var p api.PairResult
	var err error
	switch {
	case isSixDigits(digits):
		var sp *spinner
		if interactiveMode {
			sp = startSpinner("Connecting with pairing code…")
		}
		p, err = c.JoinVia(ctx, digits, backend)
		if sp != nil {
			sp.Stop()
		}
	case len(args) == 1:
		var sp *spinner
		if interactiveMode {
			sp = startSpinner("Connecting with pairing ticket…")
		}
		p, err = c.PairVia(ctx, strings.TrimSpace(args[0]), backend)
		if sp != nil {
			sp.Stop()
		}
	default:
		return usageError("usage: unic device add [6-digit code | ticket] [--backend INSTANCE]")
	}
	if err != nil {
		return err
	}
	if interactiveMode {
		return finishInteractivePairing(ctx, c, p, backend)
	}
	return finishPairing(ctx, c, p)
}

func runInteractiveInvite(ctx context.Context, c *api.Client, backend string, noQR bool) error {
	before := make(map[string]int64)
	if st, err := c.Status(ctx); err == nil {
		for _, p := range st.Pending {
			before[p.ID] = p.Revision
		}
	}
	code, err := c.NewCodeVia(ctx, backend)
	if err != nil {
		return err
	}

	digits := strings.ReplaceAll(code.Code, "-", "")
	fmt.Printf("%s\n", code.Display())
	if !noQR {
		if qr, ok := renderTerminalQR(code.Code, terminalWidth(os.Stderr), errTTY); ok {
			fmt.Fprintln(os.Stderr)
			fmt.Fprint(os.Stderr, qr)
		}
	}
	fmt.Fprintf(os.Stderr, "\nOn the other device: scan the QR, enter %s, or run `%s pair %s`.\n", code.Display(), pairingCLI(), digits)

	sp := startSpinner(fmt.Sprintf("Waiting for another device to join… (expires %s, Ctrl+C to cancel)", code.Expires().Format("15:04:05")))
	wctx, cancel := context.WithDeadline(ctx, code.Expires().Add(time.Second))
	defer cancel()

	var consumedAt time.Time
	for {
		st, serr := c.Status(wctx)
		if serr == nil {
			for _, pending := range st.Pending {
				if pending.ByCode && before[pending.ID] != pending.Revision {
					sp.Stop()
					return reviewPendingInteractive(ctx, c, pending.ID, "", backend)
				}
			}
		}

		now, cerr := c.Code(wctx)
		switch {
		case ctx.Err() != nil:
			sp.Stop()
			return &incompleteError{"pairing cancelled"}
		case wctx.Err() != nil:
			sp.Stop()
			return &incompleteError{"pairing code expired"}
		case errors.Is(serr, api.ErrNoDaemon) || errors.Is(cerr, api.ErrNoDaemon):
			sp.Stop()
			return &incompleteError{"the service stopped while waiting for a device to join"}
		case cerr == nil && now.Code != "" && now.Code != code.Code:
			sp.Stop()
			return &incompleteError{"pairing code was replaced by a newer code"}
		case cerr == nil && now.Code == "":
			if consumedAt.IsZero() {
				consumedAt = time.Now()
			} else if time.Since(consumedAt) > 2*time.Second {
				sp.Stop()
				return &incompleteError{"pairing code was cancelled or expired"}
			}
		}

		select {
		case <-wctx.Done():
		case <-time.After(pollEvery):
		}
	}
}

func runInteractiveApprove(ctx context.Context, c *api.Client, args []string) error {
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		for _, p := range st.Pending {
			if p.ID == args[0] {
				return reviewPendingInteractive(ctx, c, p.ID, "", "")
			}
		}
		return fmt.Errorf("no pending request for this ID on this device; run `%s device list` and use the ID under \"Waiting for your approval\" (approve any request on the other device there)", pairingCLI())
	}
	if len(st.Pending) == 0 {
		fmt.Println("No pending pairing requests.")
		return nil
	}
	if len(st.Pending) == 1 {
		return reviewPendingInteractive(ctx, c, st.Pending[0].ID, "", "")
	}

	fmt.Fprintln(os.Stderr, "Pending pairing requests:")
	valid := make([]string, len(st.Pending))
	for i, p := range st.Pending {
		idx := strconv.Itoa(i + 1)
		valid[i] = idx
		fmt.Fprintf(os.Stderr, "  [%d] %s  (%s)\n", i+1, p.Name, pendingProvenance(p))
	}
	choice, err := promptChoice(ctx, fmt.Sprintf("Select a request [1-%d, q to quit]: ", len(st.Pending)), valid, "")
	if err != nil {
		return err
	}
	idx, _ := strconv.Atoi(choice)
	return reviewPendingInteractive(ctx, c, st.Pending[idx-1].ID, "", "")
}

func finishInteractivePairing(ctx context.Context, c *api.Client, p api.PairResult, backend string) error {
	if !p.Awaiting {
		fmt.Printf("paired with %s (%s)\n", p.Name, p.ID)
		return nil
	}
	return reviewPendingInteractive(ctx, c, p.ID, p.Fingerprint, backend)
}

func reviewPendingInteractive(ctx context.Context, c *api.Client, targetID, expectedFingerprint, backend string) error {
	for {
		st, err := c.Status(ctx)
		if err != nil {
			return err
		}
		var request api.PendingPeer
		for _, pending := range st.Pending {
			if pending.ID == targetID {
				request = pending
				break
			}
		}
		if request.LANRequestID != "" {
			if backend != "" || expectedFingerprint != "" {
				return &incompleteError{"review LAN Direct separately with device approve"}
			}
			printPairingCard(os.Stderr, request)
			if request.LANRequestSent {
				return &incompleteError{"waiting for the other device"}
			}
			decision, err := confirmPairingDecision(ctx, !request.Trusted)
			if err != nil {
				return err
			}
			if decision == decisionLater {
				return nil
			}
			action := "allow"
			if decision == decisionReject {
				action = "reject"
			}
			_, err = c.Approve(ctx, request.ID, request.LANDecision(action, true, false))
			return err
		}
		reviewed := pairingPaths(request.Paths, backend, engineapi.BindingPending)
		if len(reviewed) == 0 {
			for _, peer := range st.Peers {
				if peer.ID != targetID {
					continue
				}
				if expectedFingerprint != "" && peer.Fingerprint != expectedFingerprint {
					continue
				}
				approved := pairingPaths(peer.Bindings, backend, engineapi.BindingAuthorized)
				if len(approved) > 0 {
					return waitForInteractivePairing(ctx, c, api.PairResult{
						PeerStatus:  peer,
						Fingerprint: peer.Fingerprint,
					}, approved, nil)
				}
			}
			return &incompleteError{"the pairing request was removed or replaced"}
		}
		if expectedFingerprint != "" && (request.Fingerprint == "" || request.Fingerprint != expectedFingerprint || len(request.Bindings) == 0) {
			return &incompleteError{"the pairing request no longer matches this join; start again with a fresh code"}
		}
		if request.Fingerprint == "" || len(request.Bindings) == 0 {
			return &incompleteError{"the pairing request is incomplete; refresh and try again"}
		}

		printPairingCard(os.Stderr, request)
		decision, err := confirmPairingDecision(ctx, true)
		if err != nil {
			return err
		}
		if decision == decisionReject {
			if err := c.Reject(ctx, request.ID); err != nil {
				return err
			}
			fmt.Printf("rejected %s (%s)\n", request.Name, request.ID)
			return nil
		}

		activeBefore := make(map[string]int64, len(request.Paths))
		for _, path := range request.Paths {
			activeBefore[path.ID] = path.LastActiveMs
		}

		// Submit the snapshot shown before the prompt. The service checks all
		// revisions together and rejects any change to the pending set.
		approval := api.Approval{Fingerprint: request.Fingerprint, Revision: request.Revision, Bindings: request.Bindings}
		_, err = c.Approve(ctx, request.ID, approval)
		if err == nil {
			return waitForInteractivePairing(ctx, c, api.PairResult{
				PeerStatus:  api.PeerStatus{ID: request.ID, Name: request.Name},
				Fingerprint: request.Fingerprint,
			}, reviewed, activeBefore)
		}
		switch api.ReasonOf(err) {
		case string(engineapi.CodeConflict), string(engineapi.CodeNotFound):
			fmt.Fprintln(os.Stderr, "Pairing request changed. Review it again.")
		default:
			return err
		}
	}
}

func printPairingCard(w io.Writer, req api.PendingPeer) {
	_, _ = fmt.Fprintf(w, "\n%s Pairing request from %q (%s)\n", style(errTTY, sOK, "✓"), req.Name, pendingProvenance(req))
	if req.LANRequestID != "" {
		_, _ = fmt.Fprintln(w, "  Selected path: LAN Direct")
		if req.Trusted {
			return
		}
	}
	_, _ = fmt.Fprintf(w, "\n  Fingerprint:\n%s\n", formatFingerprintDisplay(req.Fingerprint, errTTY))
	if req.LANRequestID == "" && len(req.Bindings) > 1 {
		_, _ = fmt.Fprintln(w, "\n  Paths to approve:")
		for _, path := range req.Paths {
			if path.State == engineapi.BindingPending {
				_, _ = fmt.Fprintf(w, "    %s\n", path.InstanceID)
			}
		}
	}
	_, _ = fmt.Fprintln(w)
}

func formatFingerprintDisplay(fp string, tty bool) string {
	groups := strings.Fields(fp)
	if len(groups) == 8 {
		line1 := strings.Join(groups[:4], " ")
		line2 := strings.Join(groups[4:], " ")
		return "  " + style(tty, sBold, line1) + "\n  " + style(tty, sBold, line2)
	}
	return "  " + style(tty, sBold, fp)
}

func pendingProvenance(p api.PendingPeer) string {
	switch {
	case p.ByCode:
		return "used pairing code"
	case p.Via != "":
		return "introduced by " + p.Via
	default:
		return "connected directly"
	}
}

func pairingPaths(paths []engineapi.DeviceBinding, backend, state string) []string {
	var ids []string
	for _, path := range paths {
		if path.State == state && (backend == "" || path.InstanceID == backend) {
			ids = append(ids, path.ID)
		}
	}
	return ids
}

func confirmPairingDecision(ctx context.Context, compare bool) (pairingDecision, error) {
	if compare {
		fmt.Fprintln(os.Stderr, "Compare all 8 groups on both devices.")
	}
	for {
		fmt.Fprint(os.Stderr, "[y] Approve   [r] Reject   [n] Later (default: n): ")
		line, err := readLineContext(ctx, os.Stdin)
		if ctx.Err() != nil || errors.Is(err, io.EOF) || (err == nil && !strings.HasSuffix(line, "\n")) {
			fmt.Fprintln(os.Stderr)
			return decisionLater, &incompleteError{"pairing cancelled before local approval"}
		}
		if err != nil {
			return decisionLater, fmt.Errorf("read pairing confirmation: %w", err)
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return decisionApprove, nil
		case "r", "reject":
			return decisionReject, nil
		case "", "n", "no":
			return decisionLater, &incompleteError{"pairing cancelled before local approval"}
		default:
			fmt.Fprintln(os.Stderr, "Enter y to approve, r to reject, or n to decide later.")
		}
	}
}

func waitForInteractivePairing(ctx context.Context, c *api.Client, p api.PairResult, reviewed []string, activeBefore map[string]int64) error {
	sp := startSpinner(fmt.Sprintf("Approved on this device. Approve on %q. Waiting up to %s for a connection…", p.Name, pairingWindow))
	wctx, cancel := context.WithTimeout(ctx, pairingWindow)
	defer cancel()
	peer, err := pollPairingConnection(wctx, c, p.ID, reviewed, activeBefore)
	sp.Stop()
	switch {
	case err == nil:
		fmt.Printf("approved: connected to %s (%s)\n", peer.Name, peer.ID)
		return nil
	case ctx.Err() != nil:
		return &incompleteError{"approved on this device; interrupted while waiting for a connection"}
	case wctx.Err() != nil:
		return &incompleteError{fmt.Sprintf("approved on this device; pairing did not connect within %s", pairingWindow)}
	case errors.Is(err, api.ErrNoDaemon):
		return &incompleteError{"approved on this device; the service stopped before the connection opened"}
	default:
		return err
	}
}

func terminalWidth(f *os.File) int {
	if f == nil || !term.IsTerminal(int(f.Fd())) {
		return 0
	}
	w, _, err := term.GetSize(int(f.Fd()))
	if err != nil || w <= 0 {
		return 0
	}
	return w
}

// renderTerminalQR renders payload as a compact Unicode half-block QR code
// suitable for mobile scanning. It returns ("", false) when the terminal is
// non-interactive, dumb, or narrower than the QR code.
func renderTerminalQR(payload string, maxWidth int, colorTTY bool) (string, bool) {
	if payload == "" || !colorTTY {
		return "", false
	}
	qr, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return "", false
	}
	matrix := qr.Bitmap()
	n := len(matrix)
	if n == 0 {
		return "", false
	}
	// Trim 2 modules from go-qrcode's default 4-module quiet zone to keep a crisp
	// 2-module white border while staying compact (~25 cols x 13 rows for a 6-digit code).
	trim := 2
	if n <= trim*2+4 {
		trim = 0
	}
	start, end := trim, n-trim
	side := end - start
	if maxWidth > 0 && maxWidth < side+2 {
		return "", false
	}

	var b strings.Builder
	const (
		// Explicit black foreground on white background so the QR scans reliably
		// on both dark and light terminal themes.
		sgrBW    = "\x1b[30;47m"
		sgrReset = "\x1b[0m"
	)
	for y := start; y < end; y += 2 {
		b.WriteString("  ")
		b.WriteString(sgrBW)
		for x := start; x < end; x++ {
			upper := matrix[y][x]
			lower := false
			if y+1 < end {
				lower = matrix[y+1][x]
			}
			switch {
			case upper && lower:
				b.WriteRune('█')
			case upper && !lower:
				b.WriteRune('▀')
			case !upper && lower:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteString(sgrReset)
		b.WriteByte('\n')
	}
	return b.String(), true
}

func decideLAN(ctx context.Context, c *api.Client, approve bool, args []string) error {
	pending, err := c.Pending(ctx)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.LANRequestID == "" || args[0] != "lan:"+p.LANRequestID {
			continue
		}
		decision, err := reviewLANChoice(p, approve, args)
		if err != nil {
			return err
		}
		_, err = c.Approve(ctx, p.ID, decision)
		return err
	}
	return errors.New("LAN request expired or replaced")
}

func reviewLANChoice(p api.PendingPeer, approve bool, args []string) (api.Approval, error) {
	if !approve && len(args) == 1 {
		action := "reject"
		if p.LANRequestSent {
			action = "cancel"
		}
		return p.LANDecision(action, false, false), nil
	}
	if !approve || len(args) < 2 || len(args) > 3 {
		return api.Approval{}, errors.New("select lan, tailcat or both and include the verified fingerprint for a new device")
	}
	scope := args[1]
	if scope != "lan" && scope != "tailcat" && scope != "both" {
		return api.Approval{}, errors.New("unknown scope")
	}
	a := p.LANDecision("allow", scope != "tailcat", scope != "lan")
	if len(a.Bindings) == 0 || scope == "both" && len(a.Bindings) != 2 {
		return api.Approval{}, errors.New("selected paths unavailable")
	}
	if !p.Trusted && len(args) != 3 {
		return api.Approval{}, errors.New("compare the fingerprints on both devices first")
	}
	if len(args) == 3 {
		a.Fingerprint = args[2]
	}
	return a, nil
}
