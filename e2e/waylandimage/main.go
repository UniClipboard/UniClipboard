//go:build darwin || linux

// Command waylandimage exercises a bounded image offer against a fake
// data-control compositor. It does not establish native desktop acceptance.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/waylandwire"
)

type scenario struct {
	name, manager string
	offers        []string
	mime          string
	body          []byte
	maxBytes      int64
	empty         bool
	stall         bool
	requests      *atomic.Int32
}

type outcome struct {
	MIME         string `json:"mime,omitempty"`
	Rank         *int   `json:"rank,omitempty"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
	ReadSHA256   string `json:"read_sha256,omitempty"`
	Error        string `json:"error,omitempty"`
}

func main() {
	root, err := os.MkdirTemp(os.TempDir(), "unic-wl-image-")
	must(err)
	defer func() { must(os.RemoveAll(root)) }()
	var pngBytes bytes.Buffer
	must(png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	var jpegBytes bytes.Buffer
	must(jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil))
	tiffBytes := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 0, 0}
	gifBytes, err := os.ReadFile("engine/testdata/original-image-v2/animation.gif")
	must(err)
	webpBytes, err := os.ReadFile("engine/testdata/original-image-v2/animation.webp")
	must(err)
	heicBytes, err := os.ReadFile("engine/testdata/original-image-v2/still.heic")
	must(err)
	heifBytes, err := os.ReadFile("engine/testdata/original-image-v2/still.heif")
	must(err)
	cases := []scenario{
		{name: "ext_multi_mime", manager: "ext_data_control_manager_v1", offers: []string{"text/plain", "image/png", "image/heic", "image/gif"}, mime: "image/gif", body: gifBytes},
		{name: "zwlr_webp", manager: "zwlr_data_control_manager_v1", offers: []string{"image/webp"}, mime: "image/webp", body: webpBytes},
		{name: "ext_heic", manager: "ext_data_control_manager_v1", offers: []string{"image/heic"}, mime: "image/heic", body: heicBytes},
		{name: "ext_heif", manager: "ext_data_control_manager_v1", offers: []string{"image/heif"}, mime: "image/heif", body: heifBytes},
		{name: "ext_png", manager: "ext_data_control_manager_v1", offers: []string{"image/png"}, mime: "image/png", body: pngBytes.Bytes()},
		{name: "exact_host_limit", manager: "ext_data_control_manager_v1", offers: []string{"image/png"}, mime: "image/png", body: pngBytes.Bytes(), maxBytes: int64(pngBytes.Len())},
		{name: "ext_jpeg", manager: "ext_data_control_manager_v1", offers: []string{"image/jpeg"}, mime: "image/jpeg", body: jpegBytes.Bytes()},
		{name: "ext_tiff", manager: "ext_data_control_manager_v1", offers: []string{"image/tiff"}, mime: "image/tiff", body: tiffBytes},
		{name: "wrong_container", manager: "ext_data_control_manager_v1", offers: []string{"image/webp", "image/gif"}, mime: "image/gif", body: pngBytes.Bytes()},
		{name: "unknown_length_limit", manager: "ext_data_control_manager_v1", offers: []string{"image/webp"}, mime: "image/webp", body: webpBytes, maxBytes: 32},
		{name: "empty_image_body", manager: "ext_data_control_manager_v1", offers: []string{"image/png"}, mime: "image/png"},
		{name: "unsupported_image", manager: "ext_data_control_manager_v1", offers: []string{"image/avif", "text/plain"}},
		{name: "empty_selection", manager: "ext_data_control_manager_v1", empty: true},
		{name: "stalled_pipe", manager: "ext_data_control_manager_v1", offers: []string{"image/png"}, mime: "image/png", stall: true},
	}
	results := make(map[string]outcome, len(cases))
	for i, fixture := range cases {
		fixture.requests = &atomic.Int32{}
		path := filepath.Join(root, fmt.Sprintf("s%d", i))
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		must(err)
		serverDone := make(chan error, 1)
		go func() { serverDone <- serve(listener, fixture) }()
		must(os.Setenv("WAYLAND_DISPLAY", path))
		timeout := 2 * time.Second
		if fixture.stall {
			timeout = 100 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		got, readErr := waylandwire.ReadImage(ctx, []string{
			"image/png", "image/jpeg", "image/tiff", "image/webp", "image/gif", "image/heic", "image/heif",
		}, fixture.maxBytes)
		cancel()
		must(listener.Close())
		must(<-serverDone)
		expectedRequests := int32(0)
		if fixture.mime != "" {
			expectedRequests = 1
		}
		assert(fixture.requests.Load() == expectedRequests, "selected MIME must be requested exactly once")
		result := outcome{MIME: got.MIME}
		if got.MIME != "" {
			rank := got.Rank
			result.Rank = &rank
		}
		if len(fixture.body) > 0 {
			hash := sha256.Sum256(fixture.body)
			result.SourceSHA256 = hex.EncodeToString(hash[:])
		}
		if readErr != nil {
			var imageErr *imagecapture.Error
			if !errors.As(readErr, &imageErr) {
				panic(readErr)
			}
			result.Error = string(imageErr.Code)
		} else if len(got.Data) > 0 {
			if !bytes.Equal(got.Data, fixture.body) {
				panic("Wayland bytes changed")
			}
			hash := sha256.Sum256(got.Data)
			result.ReadSHA256 = hex.EncodeToString(hash[:])
		}
		results[fixture.name] = result
	}
	assert(results["ext_multi_mime"].MIME == "image/gif" && *results["ext_multi_mime"].Rank == 3, "canonical selection")
	assert(results["zwlr_webp"].MIME == "image/webp", "zwlr selection")
	assert(results["ext_heic"].MIME == "image/heic", "HEIC selection")
	assert(results["ext_heif"].MIME == "image/heif", "HEIF selection")
	assert(results["ext_png"].MIME == "image/png", "PNG selection")
	assert(results["exact_host_limit"].MIME == "image/png", "exact host limit")
	assert(results["ext_jpeg"].MIME == "image/jpeg", "JPEG selection")
	assert(results["ext_tiff"].MIME == "image/tiff", "TIFF selection")
	assert(results["wrong_container"].Error == "invalid_argument", "wrong container terminal failure")
	assert(results["unknown_length_limit"].Error == "limit_exceeded", "bounded pipe")
	assert(results["empty_image_body"].Error == "invalid_argument", "empty image body")
	assert(results["unsupported_image"].Error == "unsupported", "unsupported image terminal failure")
	assert(results["empty_selection"].MIME == "" && results["empty_selection"].Error == "", "empty selection")
	assert(results["stalled_pipe"].Error == "unavailable", "stalled pipe terminal failure")
	output := struct {
		Fixture string             `json:"fixture"`
		Cases   map[string]outcome `json:"cases"`
	}{"fake_wayland_data_control", results}
	encoded, err := json.MarshalIndent(output, "", "  ")
	must(err)
	fmt.Println(string(encoded))
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func assert(ok bool, message string) {
	if !ok {
		panic(message)
	}
}

func send(conn *net.UnixConn, object uint32, opcode uint16, body []byte) error {
	msg := make([]byte, 8+len(body))
	binary.LittleEndian.PutUint32(msg[0:4], object)
	binary.LittleEndian.PutUint32(msg[4:8], uint32(len(msg))<<16|uint32(opcode))
	copy(msg[8:], body)
	_, err := conn.Write(msg)
	return err
}

func serve(listener *net.UnixListener, fixture scenario) error {
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	server := &fakeCompositor{conn: conn, fixture: fixture}
	defer server.closePendingFDs()
	for {
		for len(server.buffered) >= 8 {
			word := binary.LittleEndian.Uint32(server.buffered[4:8])
			size := int(word >> 16)
			if size < 8 {
				return errors.New("bad request frame")
			}
			if len(server.buffered) < size {
				break
			}
			object := binary.LittleEndian.Uint32(server.buffered[:4])
			body := server.buffered[8:size]
			server.buffered = server.buffered[size:]
			if err := server.handleRequest(object, uint16(word), body); err != nil {
				return err
			}
		}
		if err := server.readPacket(); err != nil {
			if errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

type fakeCompositor struct {
	conn     *net.UnixConn
	fixture  scenario
	buffered []byte
	fdQueue  []int
	registry uint32
	device   uint32
}

func (s *fakeCompositor) closePendingFDs() {
	for _, fd := range s.fdQueue {
		_ = syscall.Close(fd)
	}
}

func (s *fakeCompositor) readPacket() error {
	var payload [4096]byte
	var control [256]byte
	n, oobn, _, _, err := s.conn.ReadMsgUnix(payload[:], control[:])
	if err != nil {
		return err
	}
	s.buffered = append(s.buffered, payload[:n]...)
	messages, err := syscall.ParseSocketControlMessage(control[:oobn])
	if err != nil {
		return err
	}
	for _, message := range messages {
		fds, err := syscall.ParseUnixRights(&message)
		if err != nil {
			return err
		}
		s.fdQueue = append(s.fdQueue, fds...)
	}
	return nil
}

func (s *fakeCompositor) handleRequest(object uint32, opcode uint16, body []byte) error {
	const offerID = 50
	switch {
	case object == waylandwire.DisplayID && opcode == waylandwire.OpGetRegistry:
		s.registry = binary.LittleEndian.Uint32(body[:4])
		return s.sendGlobals()
	case object == waylandwire.DisplayID && opcode == waylandwire.OpSync:
		if s.device != 0 {
			if err := s.sendSelection(); err != nil {
				return err
			}
		}
		return send(s.conn, binary.LittleEndian.Uint32(body[:4]), waylandwire.CallbackDone, waylandwire.EncodeU32s(0))
	case object != 0 && opcode == 1 && s.registry != 0 && len(body) == 8:
		s.device = binary.LittleEndian.Uint32(body[:4])
	case object == offerID && opcode == 0:
		return s.sendBody(body)
	}
	return nil
}

func (s *fakeCompositor) sendGlobals() error {
	for _, global := range []struct {
		id, version uint32
		name        string
	}{{10, 1, "wl_seat"}, {11, 2, s.fixture.manager}} {
		payload := append(waylandwire.EncodeU32s(global.id), waylandwire.EncodeString(global.name)...)
		payload = append(payload, waylandwire.EncodeU32s(global.version)...)
		if err := send(s.conn, s.registry, waylandwire.RegistryGlobal, payload); err != nil {
			return err
		}
	}
	return nil
}

func (s *fakeCompositor) sendSelection() error {
	const offerID = 50
	selection := uint32(offerID)
	if s.fixture.empty {
		selection = 0
	} else {
		if err := send(s.conn, s.device, 0, waylandwire.EncodeU32s(offerID)); err != nil {
			return err
		}
		for _, mime := range s.fixture.offers {
			if err := send(s.conn, offerID, 0, waylandwire.EncodeString(mime)); err != nil {
				return err
			}
		}
	}
	return send(s.conn, s.device, 1, waylandwire.EncodeU32s(selection))
}

func (s *fakeCompositor) sendBody(body []byte) error {
	if len(body) < 8 {
		return errors.New("bad requested MIME")
	}
	size := int(binary.LittleEndian.Uint32(body[:4]))
	if size < 1 || size > len(body)-4 || body[4+size-1] != 0 || string(body[4:4+size-1]) != s.fixture.mime {
		return errors.New("wrong requested MIME")
	}
	s.fixture.requests.Add(1)
	if len(s.fdQueue) == 0 {
		return errors.New("offer receive missing fd")
	}
	fd := s.fdQueue[0]
	s.fdQueue = s.fdQueue[1:]
	file := os.NewFile(uintptr(fd), "fake-wayland-offer")
	if file == nil {
		return errors.New("invalid offer fd")
	}
	if s.fixture.stall {
		time.Sleep(200 * time.Millisecond)
		return file.Close()
	}
	_, writeErr := file.Write(s.fixture.body)
	closeErr := file.Close()
	if writeErr != nil && (s.fixture.maxBytes <= 0 || !errors.Is(writeErr, syscall.EPIPE)) {
		return writeErr
	}
	return closeErr
}
