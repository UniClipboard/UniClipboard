package engine

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

// Failure inventory: abort publishes a receipt, completion retains caller
// bytes, or replay installs the same temporary transfer twice.
func TestTemporaryTransferOwnershipE2E(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.Close(bg); err != nil {
			t.Error(err)
		}
	}()
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	const original = "temporary transfer fixture"
	data := []byte(original)
	offer := api.TransferOffer{
		TransferID: "aborted", View: "view",
		Parts: []api.TransferPart{{MIME: MimeText, Size: int64(len(data))}},
	}
	inbox, err := e.AdmitTransfer(bg, offer)
	if err != nil {
		t.Fatal(err)
	}
	inbox.Abort()
	if rows, err := e.ListReceived(bg); err != nil || len(rows) != 0 {
		t.Fatalf("after abort: %d receipts, %v", len(rows), err)
	}
	offer.TransferID = "completed"
	inbox, err = e.AdmitTransfer(bg, offer)
	if err != nil {
		t.Fatal(err)
	}
	inbox.Complete(api.TransferContent{Representations: []api.TransferRepresentation{{MIME: MimeText, Data: data}}})
	clear(data)
	rows, err := e.ListReceived(bg)
	if err != nil || len(rows) != 1 || rows[0].ChannelID != "transfer" {
		t.Fatalf("after completion: %d receipts, %v", len(rows), err)
	}
	h, err := e.RetainContent(bg, rows[0].Content.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.ReleaseContent(bg, h.LeaseID); err != nil {
			t.Error(err)
		}
	}()
	if len(h.Content.Parts) != 1 || readAll(t, e, h.LeaseID, h.Content.Parts[0].ID) != original {
		t.Fatal("input reuse changed installed content")
	}
	if _, err := e.AdmitTransfer(bg, offer); code(err) != api.CodePermissionDenied {
		t.Fatalf("duplicate admission: %v", err)
	}
}
