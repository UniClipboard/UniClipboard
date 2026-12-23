package engine

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

// Each case owns both profiles. The host observations and peer transport are simulated.
// Keep real delays out of the default test suite.
func TestImageEchoMatrix(t *testing.T) {
	if os.Getenv("UNIC_IMAGE_ECHO_MATRIX") != "1" {
		t.Skip("opt-in paired image matrix")
	}
	for _, name := range []string{"05-delay", "07-12000", "01-idle", "04-formats", "06-reencode", "07-100", "07-2900", "07-3100", "08-file", "08-image", "09-explicit", "10-replay", "11-pixel", "11-caption", "11-html", "11-files", "12-independent", "12-replaced", "13-stripped", "13-foreign", "13-preserved", "14-audit", "04-phone-size"} {
		t.Run(name, func(t *testing.T) { t.Parallel(); runImageMatrix(t, name) })
	}
}

func TestImageEchoLifecycleMatrix(t *testing.T) {
	if os.Getenv("UNIC_IMAGE_ECHO_MATRIX") != "1" {
		t.Skip("opt-in paired image matrix")
	}
	for _, name := range []string{"15-token", "16-failed", "16-deferred", "17-resume", "18-competing", "19-large-reencode", "19-bytes", "19-file-limit", "19-file-over", "20-jpeg", "20-gif", "21-triangle", "23-extension", "23-batch", "24-restore"} {
		t.Run(name, func(t *testing.T) { t.Parallel(); runImageMatrix(t, name) })
	}
}

type echoCounts struct{ Sends, Receipts, History, Blocks int }
type echoSample struct {
	Ms    int64
	Event string
	A, B  echoCounts
}

func runImageMatrix(t *testing.T, name string) {
	ctx := t.Context()
	started := time.Now()
	var samples []echoSample
	var actions []string
	t.Cleanup(func() {
		result := "PASS"
		if t.Failed() {
			result = "FAIL"
		}
		data, err := json.MarshalIndent(map[string]any{"case": name, "scope": "paired Engine, synthetic observations", "result": result, "samples": samples, "actions": actions}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err = os.WriteFile(filepath.Join(t.ArtifactDir(), "receipt.json"), data, 0o600); err != nil {
			t.Error(err)
		}
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	host := func(info api.DeviceInfo) node {
		n := newContentNode(t, func(o *Options) {
			o.LocalDeviceInfo = info
			o.Audit = &api.AuditOptions{Enabled: true}
			formats := []string{MimePNG, MimeText, MimeHTML, "image/jpeg", "image/gif"}
			o.HostCapabilities = api.HostCapabilities{ReadFormats: formats, WriteFormats: formats, ReadFiles: true, WriteFiles: true, Observe: api.AbilityAvailable, Apply: api.AbilityAvailable}
		})
		start(t, n)
		return n
	}
	a := host(api.DeviceInfo{Kind: api.DeviceKindPhone, OS: api.DeviceOSiOS})
	b := host(api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSWindows})
	pairTwo(t, a, b)
	counts := func(n node) echoCounts {
		t.Helper()
		var c echoCounts
		ops, err := n.e.ListOperations(ctx)
		must(err)
		for _, op := range ops {
			if op.Kind == api.OperationSend {
				c.Sends++
			}
		}
		inbox, err := n.e.ListReceived(ctx)
		must(err)
		c.Receipts = len(inbox)
		h, err := n.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
		must(err)
		c.History = len(h.Items)
		must(n.e.FlushAudit(ctx))
		q, err := n.e.ListAuditTraces(ctx, api.AuditListQuery{Impact: "blocked"})
		must(err)
		c.Blocks = len(q.Traces)
		return c
	}
	sample := func(event string) echoSample {
		t.Helper()
		s := echoSample{time.Since(started).Milliseconds(), event, counts(a), counts(b)}
		samples = append(samples, s)
		t.Logf("%+v", s)
		return s
	}
	stage := func(n node, in api.ContentInput) api.ContentHandle {
		t.Helper()
		h, err := n.e.ImportContent(ctx, in)
		must(err)
		t.Cleanup(func() { _ = n.e.ReleaseContent(bg, h.LeaseID) })
		return h
	}
	img := image.NewGray(image.Rect(0, 0, 48, 64))
	if name == "04-phone-size" || name == "19-large-reencode" {
		img = image.NewGray(image.Rect(0, 0, 1206, 2622))
	}
	encode := func(pixel uint8, level png.CompressionLevel) string {
		img.SetGray(0, 0, color.Gray{Y: pixel})
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: level}
		must(enc.Encode(&buf, img))
		return buf.String()
	}
	raw := encode(53, png.DefaultCompression)
	other := encode(54, png.DefaultCompression)
	// Insert a private ancillary chunk before IEND. Keep every pixel unchanged.
	padded := func(size int) string {
		chunk := make([]byte, size-len(raw))
		binary.BigEndian.PutUint32(chunk[:4], uint32(len(chunk)-12))
		copy(chunk[4:], "unIc")
		binary.BigEndian.PutUint32(chunk[len(chunk)-4:], crc32.ChecksumIEEE(chunk[4:len(chunk)-4]))
		return raw[:len(raw)-12] + string(chunk) + raw[len(raw)-12:]
	}
	mime := MimePNG
	switch name {
	case "19-file-limit":
		raw = padded(16 << 20)
	case "19-file-over":
		raw = padded((16 << 20) + 1)
	case "20-jpeg", "20-gif":
		var buf bytes.Buffer
		if name == "20-jpeg" {
			mime = "image/jpeg"
			must(jpeg.Encode(&buf, img, nil))
		} else {
			mime = "image/gif"
			must(gif.Encode(&buf, img, nil))
		}
		raw = buf.String()
	}
	pic := func(s string) api.ContentInput {
		format := mime
		if s == other {
			format = MimePNG
		}
		return api.ContentInput{Representations: []api.RepresentationInput{rep(format, s)}}
	}
	mixed := func(mime, value string) api.ContentInput {
		in := pic(raw)
		in.Representations = append(in.Representations, rep(mime, value))
		return in
	}
	files := func() api.ContentInput { return api.ContentInput{Files: []api.FileInput{fileIn("matrix.png", raw)}} }
	targetCount := 1
	verify := func(n node, opID api.OperationID, to node, h api.ContentHandle) api.ReceivedContent {
		t.Helper()
		if opID == "" {
			t.Fatal("missing send operation")
		}
		op := waitSend(t, n.e, opID)
		if len(op.Targets) != targetCount {
			t.Fatal("unexpected target count")
		}
		for _, target := range op.Targets {
			if target.ReceiptStage != api.ReceiptStageRemoteReceived {
				t.Fatal("missing remote acknowledgement")
			}
		}
		rs, err := to.e.ListReceived(ctx)
		must(err)
		if len(rs) == 0 {
			t.Fatal("no receipt")
		}
		r := rs[0]
		if r.PeerID != selfID(n.e) || len(r.Content.Parts) != len(h.Content.Parts) {
			t.Fatal("wrong peer or part count")
		}
		got, err := to.e.RetainContent(ctx, r.Content.ID)
		must(err)
		defer func() { _ = to.e.ReleaseContent(bg, got.LeaseID) }()
		for _, p := range h.Content.Parts {
			found := false
			for _, v := range got.Content.Parts {
				if p.Name == v.Name && p.MIME == v.MIME && p.Kind == v.Kind && readAll(t, n.e, h.LeaseID, p.ID) == readAll(t, to.e, got.LeaseID, v.ID) {
					found = true
					break
				}
			}
			if !found {
				t.Fatal("payload mismatch")
			}
		}
		return r
	}
	epoch := "matrix"
	seq := uint64(1)
	_, err := b.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveBaseline})
	must(err)
	var marker string
	var canaries []string
	apply := func(data string) {
		t.Helper()
		h := stage(a, pic(data))
		res, err := a.e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(fmt.Sprint("seed-", seq)), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{selfID(b.e)}})
		must(err)
		r := verify(a, res.OperationID, b, h)
		ticket, err := b.e.BeginApply(ctx, api.ApplyRequest{ReceiptID: r.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: seq, Automatic: true})
		must(err)
		defer func() { _ = b.e.ReleaseContent(bg, ticket.LeaseID) }()
		marker = "unic-image-write:" + rand.Text()[:26] + ":"
		canaries = append(canaries, marker)
		seq++
		must(b.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, Epoch: epoch, Sequence: seq, CopyID: marker + "base", BaselineLeaseID: stage(b, pic(data)).LeaseID}))
	}
	apply(raw)
	checkpoint := time.Now()
	first := sample("checkpoint")
	if first.A.Sends != 1 || first.B.Receipts != 1 || first.B.Sends != 0 || first.A.History != 1 || first.B.History != 1 || first.B.Blocks != 0 {
		t.Fatal("invalid checkpoint")
	}
	original, err := b.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
	must(err)
	disabled := false
	var delay time.Duration
	observe := func(in api.ContentInput, prefix string, explicit bool, want api.Disposition) {
		t.Helper()
		before := sample("before")
		h := stage(b, in)
		seq++
		o := api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveChange, LeaseID: h.LeaseID, CopyID: prefix + fmt.Sprint(seq), UserInitiated: explicit}
		if explicit {
			o.CopyID = marker + "base"
		}
		if delay > 0 {
			time.Sleep(time.Until(checkpoint.Add(delay)))
		}
		at := time.Since(checkpoint).Milliseconds()
		result, err := b.e.ObserveClipboard(ctx, o)
		actions = append(actions, fmt.Sprintf("ms=%d marked=%t explicit=%t disposition=%s", at, prefix == marker, explicit, result.Disposition))
		must(err)
		if delay > 0 {
			if at < delay.Milliseconds() || at > delay.Milliseconds()+50 {
				t.Fatalf("missed timing window: %d ms for %s", at, delay)
			}
			delay = 0
		}
		if result.Disposition == api.DispSubmitted {
			verify(b, result.OperationID, a, h)
		}
		after := sample(string(result.Disposition))
		if result.Disposition != want {
			t.Fatalf("got %s want %s", result.Disposition, want)
		}
		if want == api.DispSubmitted {
			if result.HistoryID == "" || after.B.Sends != before.B.Sends+1 || after.A.Receipts != before.A.Receipts+1 || after.A.Sends != before.A.Sends || after.B.Blocks != before.B.Blocks {
				t.Fatal("incorrect send or history")
			}
			_, err = b.e.GetItem(ctx, result.HistoryID)
			must(err)
			return
		}
		if name == "10-replay" {
			for range 2 {
				again, err := b.e.ObserveClipboard(ctx, o)
				must(err)
				if again != result {
					t.Fatal("non-idempotent replay")
				}
			}
			seq++
			o.Sequence = seq
			same, err := b.e.ObserveClipboard(ctx, o)
			must(err)
			if same.Disposition != api.DispUnchanged {
				t.Fatal("duplicate generation not unchanged")
			}
			after = sample("replayed")
		}
		if !disabled {
			before.B.Blocks++
		}
		if result.HistoryID != "" || result.OperationID != "" || after.A != before.A || after.B != before.B {
			t.Fatal("blocked observation changed state or audit count")
		}
		now, err := b.e.ListHistory(ctx, api.ListHistoryRequest{Limit: 100})
		must(err)
		if len(now.Items) != 1 || now.Items[0].ID != original.Items[0].ID || now.Items[0].Origin != original.Items[0].Origin {
			t.Fatal("original record replaced")
		}
	}
	block := func(in api.ContentInput) { observe(in, marker, false, api.DispEcho) }
	send := func(in api.ContentInput, prefix string) { observe(in, prefix, false, api.DispSubmitted) }
	path := func(i int) api.ContentInput {
		return mixed(MimeText, filepath.Join(t.TempDir(), fmt.Sprintf("matrix-canary-%d.png", i)))
	}
	restore := func() api.ApplyTicket {
		t.Helper()
		ticket, err := b.e.BeginApplyHistory(ctx, api.ApplyHistoryRequest{UserRestore: true, HistoryID: original.Items[0].ID, ExpectedEpoch: epoch, ExpectedSequence: seq})
		must(err)
		t.Cleanup(func() { _ = b.e.ReleaseContent(bg, ticket.LeaseID) })
		return ticket
	}
	var third *node
	var settledC echoCounts
	switch name {
	case "21-triangle":
		c := host(api.DeviceInfo{Kind: api.DeviceKindComputer, OS: api.DeviceOSWindows})
		third = &c
		pairTwo(t, b, c)
		pairTwo(t, c, a)
		independent := stage(c, pic(raw))
		op, err := c.e.CommitContent(ctx, api.CommitRequest{RequestID: "independent", LeaseID: independent.LeaseID, DeviceIDs: []api.DeviceID{selfID(b.e)}})
		must(err)
		verify(c, op.OperationID, b, independent)
		if counts(b).Receipts != 2 || counts(c).Sends != 1 {
			t.Fatal("independent sender lost")
		}
		targetCount = 2
		h := stage(a, pic(other))
		op, err = a.e.CommitContent(ctx, api.CommitRequest{RequestID: "broadcast", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{selfID(b.e), selfID(c.e)}})
		must(err)
		_, err = c.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 1, Mode: api.ObserveBaseline})
		must(err)
		for i, n := range []node{b, c} {
			r := verify(a, op.OperationID, n, h)
			q := []uint64{seq, 1}[i]
			tk, err := n.e.BeginApply(ctx, api.ApplyRequest{ReceiptID: r.ReceiptID, ExpectedEpoch: epoch, ExpectedSequence: q, Automatic: true})
			must(err)
			t.Cleanup(func() { _ = n.e.ReleaseContent(bg, tk.LeaseID) })
			m := "unic-image-write:" + rand.Text()[:26] + ":"
			must(n.e.ReportApplyResult(ctx, api.ApplyResult{Token: tk.Token, Outcome: api.ApplyOutcomeApplied, Epoch: epoch, Sequence: q + 1, CopyID: m + "base", BaselineLeaseID: tk.LeaseID}))
			before := counts(n)
			got, err := n.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: q + 2, Mode: api.ObserveChange, LeaseID: stage(n, pic(other)).LeaseID, CopyID: m + "rewrite"})
			must(err)
			before.Blocks++
			if got.Disposition != api.DispEcho || counts(n) != before {
				t.Fatal("broadcast receiver echoed")
			}
		}
		seq += 2
		settledC = counts(c)
		state := sample("triangle")
		if state.A.Sends != 2 || state.B.Receipts != 3 || state.B.Sends != 0 || settledC.Receipts != 1 || settledC.Sends != 1 {
			t.Fatal("incorrect fanout")
		}
		actions = append(actions, fmt.Sprintf("third peer %+v", settledC))

	case "15-token":
		ticket := restore()
		seq++
		o := api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveChange, LeaseID: stage(b, pic(raw)).LeaseID, AppliedToken: ticket.Token}
		res, err := b.e.ObserveClipboard(ctx, o)
		must(err)
		if res.Disposition != api.DispEcho || res.HistoryID != "" || res.OperationID != "" {
			t.Fatal("token echo admitted")
		}
		must(b.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeDeferred}))
		o.Sequence++
		if _, err = b.e.ObserveClipboard(ctx, o); code(err) != api.CodeConflict {
			t.Fatal("expired token accepted")
		}
		state := sample("expired")
		first.B.Blocks++
		if state.A != first.A || state.B != first.B {
			t.Fatal("unexpected token effects")
		}
	case "16-failed", "16-deferred":
		ticket := restore()
		outcome := api.ApplyOutcomeFailed
		if name == "16-deferred" {
			outcome = api.ApplyOutcomeDeferred
		}
		must(b.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: outcome, ErrorCode: "write_failed"}))
		observe(pic(raw), marker, true, api.DispSubmitted)
	case "17-resume":
		must(b.e.SetRuntimeState(ctx, api.RuntimeSuspended))
		must(b.e.SetRuntimeState(ctx, api.RuntimeActive))
		epoch = "resumed"
		seq = 1
		res, err := b.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: seq, Mode: api.ObserveBaseline, LeaseID: stage(b, pic(raw)).LeaseID})
		must(err)
		state := sample("resumed")
		if res.Disposition != api.DispBaseline || state.A != first.A || state.B != first.B {
			t.Fatal("resume changed state")
		}
		eventually(t, "reconnected", func() bool { return connected(a, b) })
		send(pic(raw), marker)
	case "18-competing":
		ticket := restore()
		send(pic(other), "")
		err := b.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, Epoch: epoch, Sequence: seq + 1, BaselineLeaseID: ticket.LeaseID})
		if code(err) != api.CodeConflict {
			t.Fatalf("competing write conflict: %v", err)
		}
		send(pic(raw), marker)
	case "19-bytes":
		block(pic(padded(8 << 20)))
		// Extra ancillary metadata does not alter the image chunks.
		block(pic(padded((8 << 20) + 1)))
	case "19-file-limit":
		block(files())
	case "19-file-over":
		send(files(), marker)
	case "20-jpeg", "20-gif":
		block(pic(raw))
	case "19-large-reencode":
		send(pic(encode(53, png.NoCompression)), marker)
	case "23-extension":
		send(api.ContentInput{Files: []api.FileInput{fileIn("matrix.txt", raw)}}, "")
	case "23-batch":
		send(api.ContentInput{Files: []api.FileInput{fileIn("a.txt", "a"), fileIn("b.txt", "b")}}, marker)
	case "24-restore":
		ticket := restore()
		seq++
		marker = "unic-image-write:" + rand.Text()[:26] + ":"
		canaries = append(canaries, marker)
		must(b.e.ReportApplyResult(ctx, api.ApplyResult{Token: ticket.Token, Outcome: api.ApplyOutcomeApplied, Epoch: epoch, Sequence: seq, CopyID: marker + "base", BaselineLeaseID: ticket.LeaseID}))
		res, err := b.e.SyncRestoredHistory(ctx, ticket.Token, ticket.LeaseID)
		must(err)
		state := sample("restored")
		if !res.LocalApplied || res.OperationID != "" || state.A != first.A || state.B != first.B {
			t.Fatal("restore changed state")
		}
		block(pic(raw))
		op, err := b.e.SendHistory(ctx, api.SendHistoryRequest{RequestID: "explicit", HistoryID: original.Items[0].ID, DeviceIDs: []api.DeviceID{selfID(a.e)}})
		must(err)
		verify(b, op.OperationID, a, stage(b, pic(raw)))
		state = sample("explicit")
		if state.B.Sends != 1 || state.B.History != 1 || state.A.Receipts != 1 {
			t.Fatal("manual send changed history or delivery count")
		}

	case "01-idle":
	case "04-formats", "04-phone-size":
		block(pic(raw))
		block(files())
		block(path(0))
	case "05-delay":
		block(path(1))
		time.Sleep(12 * time.Second)
		block(path(2))
		time.Sleep(60 * time.Second)
		block(path(3))
	case "06-reencode":
		compressed := encode(53, png.NoCompression)
		if compressed == raw {
			t.Fatal("encoding did not change")
		}
		// Changed PNG metadata cannot distinguish a re-encode from an edit.
		send(pic(compressed), marker)
	case "07-100", "07-2900", "07-3100", "07-12000":
		d, err := time.ParseDuration(name[3:] + "ms")
		must(err)
		delay = d
		send(pic(raw), "")
	case "08-file":
		for range 2 {
			send(files(), "")
		}
	case "08-image":
		for range 2 {
			send(pic(raw), "")
		}
	case "09-explicit":
		for range 3 {
			observe(pic(raw), marker, true, api.DispSubmitted)
		}
	case "10-replay":
		block(pic(raw))
	case "11-pixel":
		send(pic(other), marker)
	case "11-caption":
		send(mixed(MimeText, "independent caption"), marker)
	case "11-html":
		send(mixed(MimeHTML, "<b>independent</b>"), marker)
	case "11-files":
		in := files()
		in.Files = append(in.Files, fileIn("second.png", other))
		send(in, marker)
	case "12-independent":
		send(pic(other), "")
		send(pic(raw), marker)
	case "12-replaced":
		old := marker
		apply(other)
		send(pic(raw), old)
	case "13-stripped":
		send(pic(raw), "")
	case "13-foreign":
		send(pic(raw), "unic-image-write:"+rand.Text()[:26]+":")
	case "13-preserved":
		block(pic(raw))
	case "14-audit":
		block(path(1))
		block(path(2))
		must(b.e.SetAuditEnabled(ctx, false))
		disabled = true
		block(path(3))
		must(b.e.SetAuditEnabled(ctx, true))
		disabled = false
		if sample("reenabled").B.Blocks != 2 {
			t.Fatal("lost trace or backfill")
		}
	default:
		t.Fatal("unimplemented case")
	}
	end := sample("settled")
	last := time.Now()
	for _, s := range []int{3, 12, 30, 60} {
		time.Sleep(time.Until(last.Add(time.Duration(s) * time.Second)))
		now := sample(fmt.Sprint("watch-", s))
		if now.A != end.A || now.B != end.B || (third != nil && counts(*third) != settledC) {
			t.Fatal("late side effect")
		}
	}
	if end.B.Blocks > 0 {
		q := api.AuditListQuery{ReasonCode: "clipboard_echo", Impact: "blocked"}
		traces, err := b.e.ListAuditTraces(ctx, q)
		must(err)
		if len(traces.Traces) != end.B.Blocks {
			t.Fatal("wrong filtered audit count")
		}
		for _, tr := range traces.Traces {
			detail, ok, err := b.e.GetAuditTrace(ctx, tr.TraceID)
			must(err)
			if !ok || tr.Origin != "local_system" || tr.PrimaryReason != "clipboard_echo" || tr.HistoryID != "" || tr.AttemptCount != 0 || tr.ContentType == "" || tr.SizeBytes <= 0 || tr.ItemCount < 1 || tr.Stages.Processing != "skipped" || tr.Stages.Commit != "skipped" || tr.Stages.Sync != "skipped" || len(detail.Steps) != 2 || detail.Steps[0].Type != "capture.echo" || detail.Steps[1].Type != "end.terminated" {
				t.Fatal("incomplete blocked trace")
			}
		}
		for _, format := range []string{"jsonl", "csv"} {
			var out bytes.Buffer
			must(b.e.ExportAudit(ctx, format, q, &out))
			if !bytes.Contains(out.Bytes(), []byte("clipboard_echo")) {
				t.Fatal("missing exported evidence")
			}
			for _, secret := range append(canaries, "matrix-canary-", raw, fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))) {
				if bytes.Contains(out.Bytes(), []byte(secret)) {
					t.Fatal("unsafe export")
				}
			}
		}
	}
	actions = append(actions, "post-control")
	send(pic(other), "")
	if name == "14-audit" {
		must(b.e.Close(ctx))
		opts, _ := newOpts(t, b.dir)
		opts.Audit = &api.AuditOptions{Enabled: true}
		reopened, err := New(ctx, opts)
		must(err)
		defer func() { _ = reopened.Close(bg) }()
		must(reopened.Start(ctx))
		traces, err := reopened.ListAuditTraces(ctx, api.AuditListQuery{ReasonCode: "clipboard_echo", Impact: "blocked"})
		must(err)
		if len(traces.Traces) != end.B.Blocks {
			t.Fatal("audit count changed across restart")
		}
		actions = append(actions, "verified restart")
	}
}
