package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/sqldb"
)

func runD5(ctx context.Context, root string) (result error) {
	var ready struct {
		Map string `json:"map_url"`
	}
	data, err := os.ReadFile(filepath.Join(root, "derp.json"))
	if err != nil || json.Unmarshal(data, &ready) != nil || !loopbackURL(ready.Map) {
		return errors.New("missing local DERP")
	}
	sender, err := startPeer(ctx, filepath.Join(root, "sender"), "D5 Sender", ready.Map, "")
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, closePeer(sender)) }()
	dir := filepath.Join(root, "receiver")
	receiver, err := startPeer(ctx, dir, receiverName, ready.Map, "")
	if err != nil {
		return err
	}
	setup, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	pairErr := pairProfiles(setup, sender, receiver, false)
	local, localErr := sender.GetState(setup)
	remote, remoteErr := receiver.GetState(setup)
	if errors.Join(pairErr, localErr, remoteErr, closePeer(receiver)) != nil || local.Self.ID == "" || remote.Self.ID == "" {
		return errors.New("pairing failed")
	}
	peer := remote.Self.ID
	images := make([][]byte, 9)
	for index := range images {
		images[index], err = d5.PNG(index + 2)
		if err != nil {
			return err
		}
	}
	if err := sender.SetAuditEnabled(ctx, true); err != nil {
		return errors.New("enable sender audit")
	}
	input, output := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	if err := output.Encode(d5.Pair{Sender: d5.Digest([]byte(local.Self.ID)), Receiver: d5.Digest([]byte(peer))}); err != nil {
		return err
	}
	var next int
	for {
		var action string
		if err := input.Decode(&action); err != nil {
			return err
		}
		switch action {
		case "connected":
			_, binding := findPeer(ctx, sender, string(peer), "authorized")
			err = output.Encode(binding.Connection == api.Connected)
		case "send":
			var delivery d5.Delivery
			if next >= len(images) {
				return errors.New("too many sends")
			}
			delivery, err = sendImage(ctx, sender, peer, next+2, images[next], strings.TrimSuffix(ready.Map, "/derpmap.json")+"/d5-bytes")
			if err == nil {
				err = output.Encode(delivery)
			}
			next++
		case "verify":
			return verifyImages(ctx, dir, output)
		default:
			return errors.New("invalid action")
		}
		if err != nil {
			return err
		}
	}
}

func relayBytes(ctx context.Context, endpoint string) (int64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return 0, errors.New("invalid relay endpoint")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, errors.New("relay counter unavailable")
	}
	defer func() { _ = response.Body.Close() }()
	var count int64
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&count) != nil || count < 0 {
		return 0, errors.New("invalid relay counter")
	}
	return count, nil
}

func sendImage(ctx context.Context, sender *engine.Engine, peer api.DeviceID, sequence int, data []byte, endpoint string) (d5.Delivery, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var delivery d5.Delivery
	handle, err := sender.ImportContent(ctx, api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: engine.MimePNG, Size: int64(len(data)), Reader: bytes.NewReader(data),
	}}})
	if err != nil {
		return delivery, errors.New("import PNG")
	}
	defer func() { _ = sender.ReleaseContent(ctx, handle.LeaseID) }()
	before, err := relayBytes(ctx, endpoint)
	if err != nil {
		return delivery, err
	}
	start := time.Now()
	sub, err := sender.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(fmt.Sprintf("d5-%d", sequence)), LeaseID: handle.LeaseID, DeviceIDs: []api.DeviceID{peer}})
	if err != nil || sub.OperationID == "" {
		return delivery, errors.New("submit PNG")
	}
	var op engine.Operation
	err = waitFor(ctx, "remote receipt", func() bool {
		op, err = sender.GetOperation(ctx, sub.OperationID)
		return err == nil && op.Done()
	})
	elapsed := time.Since(start)
	if err != nil || op.Phase != api.PhaseCompleted || op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].PeerID != peer {
		return delivery, fmt.Errorf("wrong completion: phase=%s count=%d", op.Phase, len(op.Targets))
	}
	after, err := relayBytes(ctx, endpoint)
	if err != nil {
		return delivery, err
	}
	delta := after - before
	target := op.Targets[0]
	delivery = d5.Delivery{CommitToReceipt: elapsed, RelayBytes: &delta, Target: d5.Digest([]byte(target.PeerID)), Status: string(target.State), Receipt: string(target.ReceiptStage), Route: string(target.TransportRoute)}
	return awaitAudit(ctx, func() (d5.Delivery, error) {
		return auditDelivery(ctx, sender, string(sub.HistoryID), op, delivery)
	})
}

var errAuditPending = errors.New("pending route result")

func awaitAudit(ctx context.Context, read func() (d5.Delivery, error)) (d5.Delivery, error) {
	var event d5.Delivery
	var readErr error
	err := waitFor(ctx, "route result", func() bool {
		event, readErr = read()
		return !errors.Is(readErr, errAuditPending)
	})
	if err != nil {
		return event, err
	}
	return event, readErr
}

func auditDelivery(ctx context.Context, sender *engine.Engine, history string, op engine.Operation, delivery d5.Delivery) (d5.Delivery, error) {
	if sender.FlushAudit(ctx) != nil {
		return delivery, errors.New("flush audit")
	}
	traces, err := sender.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: history})
	if err != nil {
		return delivery, errors.New("list audit")
	}
	var matches int
	for _, trace := range traces.Traces {
		detail, found, err := sender.GetAuditTrace(ctx, trace.TraceID)
		if err != nil || !found {
			return delivery, errors.New("read audit")
		}
		for _, step := range detail.Steps {
			meta := step.Meta
			if step.Type == "sync.target_result" && step.OperationID == string(op.ID) && meta != nil && meta.ReceiptStage == delivery.Receipt && meta.Route == delivery.Route {
				matches++
				delivery.Path = meta.TransportPath
			}
		}
	}
	if matches == 0 {
		return delivery, errAuditPending
	}
	if matches > 1 {
		return delivery, errors.New("duplicate route result")
	}
	return delivery, nil
}

func verifyImages(ctx context.Context, dir string, output *json.Encoder) error {
	dsn := (&url.URL{Scheme: "file", Path: filepath.Join(dir, "unic.db")}).String()
	db, err := sql.Open(sqldb.Driver, dsn+sqldb.SearchOptions)
	if err != nil {
		return errors.New("open history")
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT i.seq,i.origin_kind,i.device_id,p.kind,p.mime,p.size,p.inline,p.blob
FROM clip_items i LEFT JOIN clip_item_parts p ON i.seq=p.item_seq ORDER BY i.seq`)
	if err != nil {
		return errors.New("query history")
	}
	defer func() { _ = rows.Close() }()
	var entries []d5.Entry
	var previous int64
	for rows.Next() {
		var origin, peer, kind, mime, blob string
		var sequence, size int64
		var data []byte
		if rows.Scan(&sequence, &origin, &peer, &kind, &mime, &size, &data, &blob) != nil || sequence <= previous || origin != "remote_device" || kind != "rep" || mime != engine.MimePNG || size <= 0 || size > maxFixtureBytes {
			return errors.New("unexpected remote record")
		}
		previous = sequence
		if blob != "" {
			if !filepath.IsLocal(blob) || filepath.Base(blob) != blob {
				return errors.New("invalid blob")
			}
			data, err = os.ReadFile(filepath.Join(dir, "history", blob, "data"))
		}
		if err != nil || int64(len(data)) != size {
			return errors.New("invalid payload")
		}
		entries = append(entries, d5.Entry{Origin: d5.Digest([]byte(peer)), SHA256: d5.Digest(data)})
	}
	if rows.Err() != nil {
		return errors.New("read history")
	}
	return output.Encode(entries)
}

func exportAudit(ctx context.Context, path string, output *json.Encoder) error {
	dsn := (&url.URL{Scheme: "file", Path: path}).String()
	db, err := sql.Open(sqldb.Driver, dsn+sqldb.SearchOptions)
	if err != nil {
		return errors.New("open audit snapshot")
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT s.operation_id,s.status,s.meta_json,t.status,t.target_id,t.receipt_stage
FROM audit_steps s LEFT JOIN audit_targets t ON s.trace_id=t.trace_id AND s.attempt_id=t.attempt_id
WHERE s.step_type='sync.target_result' ORDER BY s.at_ms,s.seq`)
	if err != nil {
		return errors.New("query sender audit")
	}
	defer func() { _ = rows.Close() }()
	var transfers []d5.Delivery
	seen := map[string]bool{}
	for rows.Next() {
		var operation, status, raw, target string
		var event d5.Delivery
		var meta api.AuditStepMeta
		if rows.Scan(&operation, &status, &raw, &event.Status, &target, &event.Receipt) != nil ||
			operation == "" || seen[operation] || status != "ok" || target == "" || json.Unmarshal([]byte(raw), &meta) != nil ||
			meta.TargetID != target || meta.TargetKind != "device" || meta.ReceiptStage != event.Receipt {
			return errors.New("invalid sender audit result")
		}
		seen[operation] = true
		event.Target, event.Route, event.Path = d5.Digest([]byte(target)), meta.Route, meta.TransportPath
		transfers = append(transfers, event)
	}
	if rows.Err() != nil || len(transfers) != 9 {
		return errors.New("expected nine distinct sender operations")
	}
	return output.Encode(transfers)
}
