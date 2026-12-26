//go:build linux || darwin

package waylandwire

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/internal/imagecapture"
)

// Image is one original encoded representation from the current regular
// selection. Rank indexes the compositor's MIME offer list; it is -1 when no
// image was offered.
type Image struct {
	MIME string
	Data []byte
	Rank int
}

// ReadImage selects and receives one encoded image on a single data-control
// connection. The pipe is bounded before its body is allocated.
func ReadImage(ctx context.Context, supported []string, hostMaxBytes int64) (Image, error) {
	return readSelection(ctx, supported, hostMaxBytes, "")
}

// ReadMarker reads only an explicitly offered, bounded native label. The
// caller checks selection generation before and after the full observation.
func ReadMarker(ctx context.Context, token string, size int64) []byte {
	value, _ := readSelection(ctx, nil, size, token)
	return value.Data
}

func readSelection(ctx context.Context, supported []string, hostMaxBytes int64, marker string) (Image, error) {
	if err := ctx.Err(); err != nil {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	path := SocketPath()
	if path == "" {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	conn, err := Dial(path)
	if err != nil {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	defer conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.uc.SetDeadline(deadline); err != nil {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	stop := context.AfterFunc(ctx, conn.Close)
	defer stop()
	deviceID, err := conn.bindDataDevice()
	if err != nil {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	offers, current, err := collectImageOffers(conn, deviceID)
	if err != nil {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	if current == 0 {
		return Image{Rank: -1}, nil
	}
	tokens, ok := offers[current]
	if !ok {
		return Image{}, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	if marker != "" {
		if !slices.Contains(tokens, marker) {
			return Image{}, nil
		}
		data, err := receiveImage(ctx, conn, current, marker, hostMaxBytes, deadline)
		return Image{Data: data}, err
	}
	candidates := make([]imagecapture.Offer, len(tokens))
	for i, token := range tokens {
		candidates[i] = imagecapture.Offer{Token: token}
	}
	decision := imagecapture.Choose(imagecapture.Request{
		Offers: candidates, Supported: supported, HostMaxBytes: hostMaxBytes,
	})
	if decision.Action == imagecapture.None {
		return Image{Rank: -1}, nil
	}
	if decision.Action == imagecapture.Reject {
		return Image{}, &imagecapture.Error{Code: decision.Code}
	}
	data, err := receiveImage(ctx, conn, current, decision.Token, decision.MaxBytes, deadline)
	if err != nil {
		return Image{}, err
	}
	if code := imagecapture.ValidateComplete(decision.MIME, bytes.NewReader(data), int64(len(data))); code != "" {
		return Image{}, &imagecapture.Error{Code: code}
	}
	return Image{MIME: decision.MIME, Data: data, Rank: decision.Rank}, nil
}

func (c *Conn) bindDataDevice() (uint32, error) {
	registry, globals, err := c.DiscoverRegistry()
	if err != nil {
		return 0, err
	}
	managerName, manager := pickImageManager(globals)
	seat := globals["wl_seat"]
	if manager.Version == 0 || seat.Version == 0 {
		return 0, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	managerID := c.AllocateID()
	seatID := c.AllocateID()
	if err := c.BindGlobal(registry, manager.Name, managerName, min(manager.Version, 2), managerID); err != nil {
		return 0, err
	}
	if err := c.BindGlobal(registry, seat.Name, "wl_seat", 1, seatID); err != nil {
		return 0, err
	}
	deviceID := c.AllocateID()
	return deviceID, c.Send(managerID, 1, EncodeU32s(deviceID, seatID), nil)
}

func pickImageManager(globals map[string]Global) (string, Global) {
	if manager := globals["ext_data_control_manager_v1"]; manager.Version >= 1 {
		return "ext_data_control_manager_v1", manager
	}
	if manager := globals["zwlr_data_control_manager_v1"]; manager.Version >= 2 {
		return "zwlr_data_control_manager_v1", manager
	}
	return "", Global{}
}

func collectImageOffers(conn *Conn, deviceID uint32) (map[uint32][]string, uint32, error) {
	callbackID := conn.AllocateID()
	if err := conn.Send(DisplayID, OpSync, EncodeU32s(callbackID), nil); err != nil {
		return nil, 0, err
	}
	offers := make(map[uint32][]string)
	var current uint32
	err := conn.readUntilCallback(callbackID, func(id uint32, opcode uint16, body []byte) {
		switch {
		case id == deviceID && opcode == 0 && len(body) >= 4:
			offers[binary.LittleEndian.Uint32(body[:4])] = nil
		case id == deviceID && opcode == 1 && len(body) >= 4:
			current = binary.LittleEndian.Uint32(body[:4])
		case opcode == 0:
			if _, ok := offers[id]; ok {
				if token, valid := decodeImageOffer(body); valid {
					offers[id] = append(offers[id], token)
				}
			}
		}
	})
	return offers, current, err
}

func decodeImageOffer(body []byte) (string, bool) {
	if len(body) < 8 {
		return "", false
	}
	size := int(binary.LittleEndian.Uint32(body[:4]))
	if size < 1 || size > len(body)-4 {
		return "", false
	}
	if body[4+size-1] != 0 {
		return "", false
	}
	return string(body[4 : 4+size-1]), true
}

func receiveImage(ctx context.Context, conn *Conn, offerID uint32, token string, maxBytes int64, deadline time.Time) ([]byte, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	defer func() { _ = reader.Close() }()
	if err := conn.Send(offerID, 0, EncodeString(token), syscall.UnixRights(int(writer.Fd()))); err != nil {
		_ = writer.Close()
		return nil, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	if err := writer.Close(); err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	if err := reader.SetReadDeadline(deadline); err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	stop := context.AfterFunc(ctx, func() { _ = reader.Close() })
	defer stop()
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.Unavailable}
	}
	if int64(len(data)) > maxBytes {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	return data, nil
}
