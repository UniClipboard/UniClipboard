package scenarios

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const unicdImageSampleInterval = 200 * time.Millisecond

type unicdImageFixture struct {
	sha256  [32]byte
	payload []byte // pre-encoded JSON body for POST /v1/submissions
}

func isUnicdImageScenario(id string) bool {
	return id == ScenarioUnicdImage || id == ScenarioUnicdImagePaired
}

func isHeadlessOnlySuite(suite []string) bool {
	if len(suite) == 0 {
		return false
	}
	for _, id := range suite {
		if !isUnicdImageScenario(id) {
			return false
		}
	}
	return true
}

func configureUnicdImageScenarios(opts *Options) error {
	if !isHeadlessOnlySuite(opts.Suite) {
		return nil
	}
	if opts.Track == TrackBoth || opts.Track == "" {
		opts.Track = TrackProduction
	}
	return nil
}

func buildUnicdImageFixtures(count int) ([]unicdImageFixture, error) {
	return imageBatch(0, count)
}

func imageBatch(offset, count int) ([]unicdImageFixture, error) {
	out := make([]unicdImageFixture, 0, count)
	for i := offset; i < offset+count; i++ {
		raw, sum, err := fixture.DeterministicImagePNG(i, fixture.UnicdImageWidth, fixture.UnicdImageHeight)
		if err != nil {
			return nil, fmt.Errorf("generate image %d: %w", i, err)
		}
		body, err := json.Marshal(map[string]any{
			"request_id": fmt.Sprintf("bench-image-%d", i),
			"snapshot": map[string]any{
				"Parts": []map[string]any{{
					"Format": "image/png",
					"Data":   base64.StdEncoding.EncodeToString(raw),
				}},
			},
		})
		if err != nil {
			return nil, fmt.Errorf("marshal submission %d: %w", i, err)
		}
		out = append(out, unicdImageFixture{sha256: sum, payload: body})
	}
	return out, nil
}

func (r *runner) unicdImagePhaseDurations() (idle, idleDiscard, settle030, settle3050 time.Duration) {
	idle = 12 * time.Second
	idleDiscard = 7 * time.Second
	settle030 = 30 * time.Second
	settle3050 = 20 * time.Second
	if r.opts.Profile == ProfileSoak {
		settle3050 = 150 * time.Second
	}
	return idle, idleDiscard, settle030, settle3050
}

func (r *runner) unicdImageBinary(track Track) string {
	if track == TrackInteractive && r.opts.Binaries.UnicdProbe != "" {
		return r.opts.Binaries.UnicdProbe
	}
	return r.opts.Binaries.Unicd
}

// startLiveSampler samples rolePIDs at interval in a background goroutine until
// stop() is called, returning all collected GroupSamples.
func startLiveSampler(ctx context.Context, phase string, rolePIDs map[string]int, expectedRoles []string, interval time.Duration) (stop func() []sampler.GroupSample) {
	if interval <= 0 {
		interval = unicdImageSampleInterval
	}
	var mu sync.Mutex
	var samples []sampler.GroupSample
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		start := time.Now()
		idx := 0
		take := func() {
			elapsed := time.Since(start).Seconds()
			// Keep missing-role evidence so a truncated window cannot pass.
			gs, _ := sampler.SampleGroup(idx, phase, elapsed, rolePIDs, expectedRoles)
			idx++
			mu.Lock()
			samples = append(samples, gs)
			mu.Unlock()
		}
		take()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				take()
			}
		}
	}()
	return func() []sampler.GroupSample {
		close(done)
		wg.Wait()
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(samples)
	}
}

func (r *runner) sampleIntervalWindow(ctx context.Context, phase string, rolePIDs map[string]int, expectedRoles []string, dur, interval time.Duration) ([]sampler.GroupSample, error) {
	stop := startLiveSampler(ctx, phase, rolePIDs, expectedRoles, interval)
	timer := time.NewTimer(dur)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		stop()
		return nil, ctx.Err()
	case <-timer.C:
	}
	return stop(), nil
}

func (r *runner) runUnicdImageOnce(ctx context.Context, track Track, round int) (report.ScenarioResult, error) {
	res := report.ScenarioResult{
		ID:             ScenarioUnicdImage,
		Dataset:        "six-1536px-png",
		Track:          string(track),
		Preset:         string(r.opts.Profile),
		Status:         "PASS",
		ExpectedRoles:  []string{"unicd"},
		Latencies:      map[string]report.LatencyMetric{},
		DerivedMetrics: map[string]float64{},
	}
	clipBefore, clipAvail, _ := r.checkClipBefore(&res)

	images, err := buildUnicdImageFixtures(fixture.UnicdImageCount)
	if err != nil {
		return res, err
	}
	derp, err := fixture.StartLoopbackDERP()
	if err != nil {
		return res, fmt.Errorf("start loopback DERP: %w", err)
	}
	defer derp.Close()

	prof, err := fixture.InitSyncProfile(ctx, fixture.SyncProfileOptions{
		UnicBin:    r.opts.Binaries.Unic,
		UnicdBin:   r.unicdImageBinary(track),
		DeviceName: fmt.Sprintf("bench-local-r%d", round),
		DERPMapURL: derp.URL(),
	})
	if err != nil {
		return res, err
	}
	defer func() {
		if !r.opts.KeepProfile {
			_ = prof.Cleanup()
		} else {
			_ = prof.StopDaemon(context.Background())
		}
	}()

	pid, err := prof.StartDaemon(ctx)
	if err != nil {
		return res, err
	}
	client := prof.HTTPClient(30 * time.Second)
	if err := waitLocalStatus(ctx, client, 25*time.Second); err != nil {
		return res, fmt.Errorf("wait for unicd status: %w", err)
	}

	rolePIDs := map[string]int{"unicd": pid}
	idleDur, idleDiscard, settle030Dur, settle3050Dur := r.unicdImagePhaseDurations()

	idleSamples, err := r.sampleIntervalWindow(ctx, "idle", rolePIDs, res.ExpectedRoles, idleDur, unicdImageSampleInterval)
	if err != nil {
		return res, err
	}
	idleSum := sampler.SummarizePhase("idle", idleSamples, res.ExpectedRoles, idleDiscard.Seconds(), idleDiscard.Seconds())
	if attr, aerr := sampler.CaptureAttribution(ctx, "idle", rolePIDs); aerr == nil && attr != nil {
		res.Attribution = append(res.Attribution, *attr)
	}

	stopLoad := startLiveSampler(ctx, "image_load", rolePIDs, res.ExpectedRoles, unicdImageSampleInterval)
	var imageMs []float64
	for i, img := range images {
		start := time.Now()
		var sub struct {
			Phase     string `json:"phase"`
			HistoryID string `json:"history_id"`
		}
		if err := doUnixJSON(ctx, client, http.MethodPost, "/v1/submissions", img.payload, &sub); err != nil {
			stopLoad()
			return res, fmt.Errorf("submit image %d: %w", i, err)
		}
		if sub.Phase != "committed" || sub.HistoryID == "" {
			stopLoad()
			return res, fmt.Errorf("submit image %d: unexpected phase=%q history_id=%q", i, sub.Phase, sub.HistoryID)
		}
		raw, err := doUnixRaw(ctx, client, http.MethodGet, "/v1/history/"+sub.HistoryID+"/content?part=0")
		if err != nil {
			stopLoad()
			return res, fmt.Errorf("read history image %d: %w", i, err)
		}
		if got := sha256.Sum256(raw); got != img.sha256 {
			stopLoad()
			return res, fmt.Errorf("history image %d SHA-256 mismatch: got %x, want %x", i, got, img.sha256)
		}
		imageMs = append(imageMs, float64(time.Since(start).Microseconds())/1000.0)
	}
	loadSamples := stopLoad()
	loadSum := sampler.SummarizePhase("image_load", loadSamples, res.ExpectedRoles, 0, 0)

	settle030Samples, err := r.sampleIntervalWindow(ctx, "settle_0_30", rolePIDs, res.ExpectedRoles, settle030Dur, unicdImageSampleInterval)
	if err != nil {
		return res, err
	}
	settle030Sum := sampler.SummarizePhase("settle_0_30", settle030Samples, res.ExpectedRoles, 0, 0)

	settle3050Samples, err := r.sampleIntervalWindow(ctx, "settle_30_50", rolePIDs, res.ExpectedRoles, settle3050Dur, unicdImageSampleInterval)
	if err != nil {
		return res, err
	}
	settle3050Sum := sampler.SummarizePhase("settle_30_50", settle3050Samples, res.ExpectedRoles, 0, 0)
	if attr, aerr := sampler.CaptureAttribution(ctx, "settle_30_50", rolePIDs); aerr == nil && attr != nil {
		res.Attribution = append(res.Attribution, *attr)
	}

	res.Phases = []sampler.PhaseSummary{idleSum, loadSum, settle030Sum, settle3050Sum}
	res.Latencies["submit_and_read_ms"] = summarizeLatency("submit_and_read_ms", imageMs, "POST /v1/submissions + GET /v1/history/{id}/content?part=0 + SHA-256 verification per 1536x1536 PNG")
	const mib = 1024 * 1024
	if ps, ok := idleSum.ByRole["unicd"]; ok {
		res.DerivedMetrics["idle_mib"] = ps.PrimaryMemoryBytes.Median / mib
	}
	if ps, ok := loadSum.ByRole["unicd"]; ok {
		res.DerivedMetrics["image_load_peak_mib"] = float64(ps.PeakPrimaryMemory) / mib
	}
	if ps, ok := settle3050Sum.ByRole["unicd"]; ok {
		res.DerivedMetrics["recovery_30_50_mib"] = ps.PrimaryMemoryBytes.Median / mib
	}
	res.DerivedMetrics["verified_images"] = float64(len(imageMs))

	verifyClipAfter(clipBefore, clipAvail, &res)
	return res, nil
}

func (r *runner) runUnicdImagePairedOnce(ctx context.Context, track Track, round int) (report.ScenarioResult, error) {
	res := report.ScenarioResult{
		ID:             ScenarioUnicdImagePaired,
		Dataset:        "six-1536px-png",
		Track:          string(track),
		Preset:         string(r.opts.Profile),
		Status:         "PASS",
		ExpectedRoles:  []string{"unicd-sender", "unicd-receiver"},
		Latencies:      map[string]report.LatencyMetric{},
		DerivedMetrics: map[string]float64{},
	}
	clipBefore, clipAvail, _ := r.checkClipBefore(&res)

	images, err := buildUnicdImageFixtures(fixture.UnicdImageCount)
	if err != nil {
		return res, err
	}
	err = r.withImagePair(ctx, track, round, nil, func(senderClient, receiverClient *http.Client, rolePIDs map[string]int) error {
		idleDur, idleDiscard, settle030Dur, settle3050Dur := r.unicdImagePhaseDurations()

		idleSamples, err := r.sampleIntervalWindow(ctx, "connected_idle", rolePIDs, res.ExpectedRoles, idleDur, unicdImageSampleInterval)
		if err != nil {
			return err
		}
		idleSum := sampler.SummarizePhase("connected_idle", idleSamples, res.ExpectedRoles, idleDiscard.Seconds(), idleDiscard.Seconds())

		stopSend := startLiveSampler(ctx, "send", rolePIDs, res.ExpectedRoles, 25*time.Millisecond)
		imageMs, sendErr := transferImages(ctx, senderClient, receiverClient, images, 0)
		sendSamples := stopSend()
		if sendErr != nil {
			return sendErr
		}
		sendSum := sampler.SummarizePhase("send", sendSamples, res.ExpectedRoles, 0, 0)

		settle030Samples, err := r.sampleIntervalWindow(ctx, "settle_0_30", rolePIDs, res.ExpectedRoles, settle030Dur, unicdImageSampleInterval)
		if err != nil {
			return err
		}
		settle030Sum := sampler.SummarizePhase("settle_0_30", settle030Samples, res.ExpectedRoles, 0, 0)

		settle3050Samples, err := r.sampleIntervalWindow(ctx, "settle_30_50", rolePIDs, res.ExpectedRoles, settle3050Dur, unicdImageSampleInterval)
		if err != nil {
			return err
		}
		settle3050Sum := sampler.SummarizePhase("settle_30_50", settle3050Samples, res.ExpectedRoles, 0, 0)
		if attr, aerr := sampler.CaptureAttribution(ctx, "settle_30_50", rolePIDs); aerr == nil && attr != nil {
			res.Attribution = append(res.Attribution, *attr)
		}

		res.Phases = []sampler.PhaseSummary{idleSum, sendSum, settle030Sum, settle3050Sum}
		res.Latencies["paired_image_ms"] = summarizeLatency("paired_image_ms", imageMs, "Sender submit through remote_received receipt and receiver history SHA-256 verification per 1536x1536 PNG")
		const mib = 1024 * 1024
		if ps, ok := idleSum.ByRole["unicd-sender"]; ok {
			res.DerivedMetrics["sender_idle_mib"] = ps.PrimaryMemoryBytes.Median / mib
		}
		if ps, ok := idleSum.ByRole["unicd-receiver"]; ok {
			res.DerivedMetrics["receiver_idle_mib"] = ps.PrimaryMemoryBytes.Median / mib
		}
		if ps, ok := sendSum.ByRole["unicd-receiver"]; ok {
			res.DerivedMetrics["receiver_send_peak_mib"] = float64(ps.PeakPrimaryMemory) / mib
		}
		if ps, ok := settle3050Sum.ByRole["unicd-sender"]; ok {
			fmt.Fprintf(os.Stderr, "round=%d settled max=%.0f\n", round, ps.PrimaryMemoryBytes.Max)
			res.DerivedMetrics["sender_recovery_30_50_mib"] = ps.PrimaryMemoryBytes.Median / mib
		}
		if ps, ok := settle3050Sum.ByRole["unicd-receiver"]; ok {
			res.DerivedMetrics["receiver_recovery_30_50_mib"] = ps.PrimaryMemoryBytes.Median / mib
		}
		res.DerivedMetrics["verified_images"] = float64(len(imageMs))

		return nil
	})
	verifyClipAfter(clipBefore, clipAvail, &res)
	return res, err
}

func (r *runner) withImagePair(ctx context.Context, track Track, round int, boards *clipboardPair, run func(*http.Client, *http.Client, map[string]int) error) (err error) {
	derp, err := fixture.StartLoopbackDERP()
	if err != nil {
		return fmt.Errorf("start loopback DERP: %w", err)
	}
	defer derp.Close()

	unicdBin := r.unicdImageBinary(track)
	senderProf, err := fixture.InitSyncProfile(ctx, fixture.SyncProfileOptions{
		UnicBin:    r.opts.Binaries.Unic,
		UnicdBin:   unicdBin,
		DeviceName: fmt.Sprintf("bench-sender-r%d", round),
		DERPMapURL: derp.URL(),
	})
	if err != nil {
		return fmt.Errorf("init sender profile: %w", err)
	}
	defer func() {
		if !r.opts.KeepProfile {
			err = errors.Join(err, senderProf.Cleanup())
		} else {
			_ = senderProf.StopDaemon(context.Background())
		}
	}()

	receiverProf, err := fixture.InitSyncProfile(ctx, fixture.SyncProfileOptions{
		UnicBin:    r.opts.Binaries.Unic,
		UnicdBin:   unicdBin,
		DeviceName: fmt.Sprintf("bench-receiver-r%d", round),
		DERPMapURL: derp.URL(),
	})
	if err != nil {
		return fmt.Errorf("init receiver profile: %w", err)
	}
	defer func() {
		if !r.opts.KeepProfile {
			err = errors.Join(err, receiverProf.Cleanup())
		} else {
			_ = receiverProf.StopDaemon(context.Background())
		}
	}()

	if boards != nil {
		senderProf.ExtraEnv = append(senderProf.ExtraEnv, boards.sender.env...)
		receiverProf.ExtraEnv = append(receiverProf.ExtraEnv, boards.receiver.env...)
	}
	senderProf.ExtraEnv = append(senderProf.ExtraEnv, "BENCH_HEAP_TIMING=1")
	defer func() {
		data, _ := os.ReadFile(filepath.Join(senderProf.HomeDir, "bench-unicd.log"))
		pattern := regexp.MustCompile(`(?m)^heap3225 \d+ (reset|tick|busy|trim)( \d+){5}$`)
		for _, line := range pattern.FindAll(data, -1) {
			fmt.Fprintf(os.Stderr, "round=%d %s\n", round, line)
		}
	}()
	senderPID, err := senderProf.StartDaemon(ctx)
	if err != nil {
		return fmt.Errorf("start sender unicd: %w", err)
	}
	receiverPID, err := receiverProf.StartDaemon(ctx)
	if err != nil {
		return fmt.Errorf("start receiver unicd: %w", err)
	}
	senderClient := senderProf.HTTPClient(30 * time.Second)
	receiverClient := receiverProf.HTTPClient(30 * time.Second)
	if err := waitLocalStatus(ctx, senderClient, 25*time.Second); err != nil {
		return fmt.Errorf("wait sender status: %w", err)
	}
	if err := waitLocalStatus(ctx, receiverClient, 25*time.Second); err != nil {
		return fmt.Errorf("wait receiver status: %w", err)
	}
	if err := PairLocalDaemons(ctx, senderClient, receiverClient); err != nil {
		return fmt.Errorf("pair daemons: %w", err)
	}

	rolePIDs := map[string]int{
		"unicd-sender":   senderPID,
		"unicd-receiver": receiverPID,
	}
	return run(senderClient, receiverClient, rolePIDs)
}

func transferImages(ctx context.Context, senderClient, receiverClient *http.Client, images []unicdImageFixture, offset int) ([]float64, error) {
	var imageMs []float64
	previousID, err := latestHistoryID(ctx, receiverClient)
	if err != nil {
		return nil, err
	}
	for index, img := range images {
		i := offset + index
		start := time.Now()
		var sub struct {
			Phase       string `json:"phase"`
			OperationID string `json:"operation_id"`
		}
		if err := doUnixJSON(ctx, senderClient, http.MethodPost, "/v1/submissions", img.payload, &sub); err != nil {
			return nil, fmt.Errorf("submit paired image %d: %w", i, err)
		}
		if sub.Phase != "committed" || sub.OperationID == "" {
			return nil, fmt.Errorf("submit paired image %d: unexpected phase=%q op=%q", i, sub.Phase, sub.OperationID)
		}
		if err := waitUntil(ctx, 25*time.Second, func() (bool, error) {
			raw, err := doUnixRaw(ctx, senderClient, http.MethodGet, "/v1/operations/"+sub.OperationID)
			if err != nil {
				return false, nil
			}
			return strings.Contains(string(raw), "remote_received"), nil
		}); err != nil {
			return nil, fmt.Errorf("wait remote_received for image %d: %w", i, err)
		}
		var newestID string
		if err := waitUntil(ctx, 25*time.Second, func() (bool, error) {
			var err error
			newestID, err = latestHistoryID(ctx, receiverClient)
			return err == nil && newestID != "" && newestID != previousID, nil
		}); err != nil {
			return nil, fmt.Errorf("wait receiver history for image %d: %w", i, err)
		}
		raw, err := doUnixRaw(ctx, receiverClient, http.MethodGet, "/v1/history/"+newestID+"/content?part=0")
		if err != nil {
			return nil, fmt.Errorf("read receiver image %d: %w", i, err)
		}
		if got := sha256.Sum256(raw); got != img.sha256 {
			return nil, fmt.Errorf("receiver image %d SHA-256 mismatch: got %x, want %x", i, got, img.sha256)
		}
		previousID = newestID
		imageMs = append(imageMs, float64(time.Since(start).Microseconds())/1000.0)
	}
	return imageMs, nil
}

// Use identity rather than a growing page length so a long run can exceed
// both the page size and the history retention limit.
func latestHistoryID(ctx context.Context, client *http.Client) (string, error) {
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := doUnixJSON(ctx, client, http.MethodGet, "/v1/history?limit=1", nil, &page); err != nil {
		return "", err
	}
	if len(page.Items) == 0 {
		return "", nil
	}
	return page.Items[0].ID, nil
}

// PairLocalDaemons joins two isolated benchmark daemons and approves both ends.
// Return only fixed stage names for the public benchmark receipt.
func PairLocalDaemons(ctx context.Context, sender, receiver *http.Client) error {
	var ticketResp struct {
		Ticket string `json:"ticket"`
	}
	if err := doUnixJSON(ctx, receiver, http.MethodPost, "/v1/pairing-ticket", nil, &ticketResp); err != nil {
		return errors.New("create pairing ticket")
	}
	if ticketResp.Ticket == "" {
		return errors.New("empty pairing ticket")
	}
	peerBody, _ := json.Marshal(map[string]string{"addr": ticketResp.Ticket})
	if err := doUnixJSON(ctx, sender, http.MethodPost, "/v1/peers", peerBody, nil); err != nil {
		return errors.New("join pairing ticket")
	}

	// Match the same pending pairing on both daemons before approving either.
	pending := func(c *http.Client) api.PendingPeer {
		var list []api.PendingPeer
		if err := doUnixJSON(ctx, c, http.MethodGet, "/v1/pending", nil, &list); err == nil && len(list) == 1 {
			return list[0]
		}
		return api.PendingPeer{}
	}
	var fromSender, fromReceiver api.PendingPeer
	if err := waitUntil(ctx, 25*time.Second, func() (bool, error) {
		fromSender, fromReceiver = pending(sender), pending(receiver)
		if fromSender.ID == "" || fromReceiver.ID == "" || fromSender.Fingerprint == "" || fromSender.Fingerprint != fromReceiver.Fingerprint {
			return false, nil
		}
		return true, nil
	}); err != nil {
		return errors.New("wait for matching pending approvals")
	}
	approve := func(c *http.Client, p api.PendingPeer) error {
		body, err := json.Marshal(api.Approval{Fingerprint: p.Fingerprint, Revision: p.Revision, Bindings: p.Bindings})
		if err != nil {
			return err
		}
		return doUnixJSON(ctx, c, http.MethodPost, "/v1/pending/"+p.ID+"/approve", body, nil)
	}
	if err := approve(sender, fromSender); err != nil {
		return errors.New("approve sender pending peer")
	}
	if err := approve(receiver, fromReceiver); err != nil {
		return errors.New("approve receiver pending peer")
	}

	// The reconnect hub already has live peers after the first pairing.
	// Only the newly approved peer establishes readiness for this pair.
	waitConnected := func(c *http.Client, peerID string) error {
		return waitUntil(ctx, 25*time.Second, func() (bool, error) {
			var st api.Status
			if err := doUnixJSON(ctx, c, http.MethodGet, "/v1/status", nil, &st); err != nil {
				return false, nil
			}
			for _, peer := range st.Peers {
				if peer.ID == peerID && peer.Connected {
					return true, nil
				}
			}
			return false, nil
		})
	}
	if err := waitConnected(sender, fromSender.ID); err != nil {
		return errors.New("wait sender connected")
	}
	if err := waitConnected(receiver, fromReceiver.ID); err != nil {
		return errors.New("wait receiver connected")
	}
	return nil
}

func waitLocalStatus(ctx context.Context, c *http.Client, timeout time.Duration) error {
	return waitUntil(ctx, timeout, func() (bool, error) {
		_, err := doUnixRaw(ctx, c, http.MethodGet, "/v1/status")
		return err == nil, nil
	})
}

func waitUntil(ctx context.Context, timeout time.Duration, fn func() (bool, error)) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ok, err := fn()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("timed out after %s", timeout)
}

func doUnixRaw(ctx context.Context, c *http.Client, method, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://unic"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func doUnixJSON(ctx context.Context, c *http.Client, method, path string, body []byte, out any) error {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unic"+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}
	return nil
}
