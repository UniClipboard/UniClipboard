//go:build linux || darwin

package waylandwire

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSelectionGeneration(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "wl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	address := &net.UnixAddr{Name: filepath.Join(dir, "test.sock"), Net: "unix"}
	listener, err := net.ListenUnix("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	client, err := Dial(address.Name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	if err := server.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const deviceID, callbackID = 7, 8
	const firstOffer, primaryOffer, nextOffer = 0xff000000, 0xff000001, 0xff000002
	selection := &Selection{conn: client, deviceID: deviceID, callbackID: callbackID}
	producer := &Conn{uc: server}
	query := func(opcode uint16, offer uint32, announce bool) string {
		if announce {
			sendSelectionTestEvent(t, producer, deviceID, opcode, EncodeU32s(offer))
		}
		sendSelectionTestEvent(t, producer, callbackID, CallbackDone, EncodeU32s(0))
		sendSelectionTestEvent(t, producer, DisplayID, displayDeleteID, EncodeU32s(callbackID))
		generation, err := selection.Generation()
		if err != nil {
			t.Fatal(err)
		}
		wantSelectionTestRequest(t, server, DisplayID, OpSync, EncodeU32s(callbackID))
		if offer != 0 {
			wantSelectionTestRequest(t, server, offer, selectionDestroyOffer, nil)
		}
		return generation
	}
	start := query(selectionRegular, firstOffer, true)
	if again := query(0, 0, false); again != start {
		t.Fatalf("without a selection event, got %s, want %s", again, start)
	}
	if primary := query(selectionPrimary, primaryOffer, true); primary != start {
		t.Fatalf("on a primary selection event, got %s, want %s", primary, start)
	}
	copied := query(selectionRegular, nextOffer, true)
	if copied == start {
		t.Fatal("a new regular selection kept the old generation")
	}
	if cleared := query(selectionRegular, 0, true); cleared == copied {
		t.Fatal("clearing the regular selection kept the old generation")
	}
	sendSelectionTestEvent(t, producer, deviceID, selectionFinished, nil)
	if generation, err := selection.Generation(); err == nil || generation != "" {
		t.Fatalf("on a finished device, got generation %q and error %v", generation, err)
	}
	if selection.conn != nil {
		t.Fatal("the finished device connection was retained")
	}
}

func sendSelectionTestEvent(t *testing.T, conn *Conn, id uint32, opcode uint16, payload []byte) {
	t.Helper()
	if err := conn.Send(id, opcode, payload, nil); err != nil {
		t.Fatal(err)
	}
}

func wantSelectionTestRequest(t *testing.T, peer io.Reader, id uint32, opcode uint16, payload []byte) {
	t.Helper()
	message := make([]byte, 8+len(payload))
	if _, err := io.ReadFull(peer, message); err != nil {
		t.Fatal(err)
	}
	wantHeader := uint32(len(message))<<16 | uint32(opcode)
	if binary.LittleEndian.Uint32(message[:4]) != id ||
		binary.LittleEndian.Uint32(message[4:8]) != wantHeader ||
		!bytes.Equal(message[8:], payload) {
		t.Fatalf("unexpected request %x for object %d opcode %d", message, id, opcode)
	}
}
