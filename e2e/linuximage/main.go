//go:build linux

// Command linuximage checks encoded images against an isolated Linux display.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.design/x/clipboard"
	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/internal/imagecapture"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/nativeboard"
)

type fixture struct {
	name, mime string
	data       []byte
	bad        bool
}

type check struct {
	MIME        string `json:"mime"`
	SourceHash  string `json:"source_sha256"`
	BoardHash   string `json:"board_sha256,omitempty"`
	Kind        string `json:"history_kind,omitempty"`
	StoredMIME  string `json:"history_mime,omitempty"`
	HistoryHash string `json:"history_sha256,omitempty"`
	ExportHash  string `json:"export_sha256,omitempty"`
	PasteHash   string `json:"clipboard_png_sha256,omitempty"`
	Error       string `json:"error,omitempty"`
}

type receipt struct {
	Platform     string           `json:"platform"`
	Mode         string           `json:"mode"`
	Display      string           `json:"display"`
	BinaryHash   string           `json:"binary_sha256"`
	DaemonHash   string           `json:"daemon_sha256,omitempty"`
	ReadFormats  []string         `json:"read_formats,omitempty"`
	WriteFormats []string         `json:"write_formats,omitempty"`
	Checks       map[string]check `json:"checks"`
}

func main() {
	mode := requiredMode()
	if mode == "wayland" {
		must(clipboard.Init())
	}
	self, err := os.Executable()
	must(err)
	selfBytes, err := os.ReadFile(self)
	must(err)
	display := os.Getenv("DISPLAY")
	if mode == "wayland" {
		display = os.Getenv("WAYLAND_DISPLAY")
	}
	out := receipt{Platform: runtime.GOOS + "/" + runtime.GOARCH,
		Mode: mode, Display: display, BinaryHash: hash(selfBytes), Checks: map[string]check{}}
	client, daemonRoot, cleanup := startDaemon(&out)
	defer cleanup()
	if client != nil {
		waitService(client)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		must(client.EnableDesktopClipboard(ctx))
		cancel()
		assertCapabilities(client, &out)
	}
	count := 0
	for _, entry := range fixtures(os.Args[2]) {
		item, next := runFixture(mode, entry, client, daemonRoot, count)
		out.Checks[entry.name], count = item, next
	}
	encoded, err := json.MarshalIndent(out, "", "  ")
	must(err)
	fmt.Println(strings.TrimSpace(string(encoded)))
}

func requiredMode() string {
	if len(os.Args) != 3 || (os.Args[1] != "x11" && os.Args[1] != "wayland") {
		panic("usage: linuximage <x11|wayland> <fixture directory>")
	}
	mode := os.Args[1]
	if (mode == "x11" && (os.Getenv("DISPLAY") == "" || os.Getenv("WAYLAND_DISPLAY") != "")) ||
		(mode == "wayland" && os.Getenv("WAYLAND_DISPLAY") == "") {
		panic("requires an isolated native display")
	}
	return mode
}

func fixtures(root string) []fixture {
	read := func(name string) []byte {
		body, err := os.ReadFile(filepath.Join(root, name))
		must(err)
		return body
	}
	var pngBody, jpegBody, tiffBody bytes.Buffer
	must(tiff.Encode(&tiffBody, image.NewNRGBA(image.Rect(0, 0, 2, 2)), nil))
	must(png.Encode(&pngBody, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	must(jpeg.Encode(&jpegBody, image.NewNRGBA(image.Rect(0, 0, 2, 2)), nil))
	return []fixture{
		{"png", "image/png", pngBody.Bytes(), false},
		{"jpeg", "image/jpeg", jpegBody.Bytes(), false},
		{"tiff", "image/tiff", tiffBody.Bytes(), false},
		{"gif", "image/gif", read("animation.gif"), false},
		{"webp", "image/webp", read("animation.webp"), false},
		{"heic", "image/heic", read("still.heic"), false},
		{"heif", "image/heif", read("still.heif"), false},
		{"wrong_container", "image/webp", pngBody.Bytes(), true},
	}
}

func startDaemon(out *receipt) (*api.Client, string, func()) {
	binary := os.Getenv("UNIC2738_DAEMON")
	if binary == "" {
		return nil, "", func() {}
	}
	body, err := os.ReadFile(binary)
	must(err)
	out.DaemonHash = hash(body)
	root, err := os.MkdirTemp(os.TempDir(), "unic2738-daemon-")
	must(err)
	must(os.WriteFile(filepath.Join(root, "config.toml"), []byte("[sync]\nenabled = false\n[telemetry]\nenabled = false\n"), 0o600))
	socket := filepath.Join(root, "u.sock")
	cmd := exec.Command(binary)
	cmd.Env = append(os.Environ(), "UNIC_HOME="+root, "UNIC_SOCK="+socket)
	log, err := os.Create(filepath.Join(root, "unicd.log"))
	must(err)
	cmd.Stdout, cmd.Stderr = log, log
	must(cmd.Start())
	cleanup := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = log.Close()
		_ = os.RemoveAll(root)
	}
	return api.NewClient(socket), root, cleanup
}

func waitService(client *api.Client) {
	for range 200 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := client.Service(ctx)
		cancel()
		if err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	panic("isolated unicd did not start")
}

func assertCapabilities(client *api.Client, out *receipt) {
	for range 100 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		caps, err := client.Capabilities(ctx)
		cancel()
		if err == nil && len(caps.Host.ReadFormats) > 0 {
			out.ReadFormats, out.WriteFormats = caps.Host.ReadFormats, caps.Host.WriteFormats
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(out.ReadFormats) == 0 {
		panic("native adapter did not register capabilities")
	}
	for _, mime := range []string{"image/png", "image/jpeg", "image/tiff", "image/webp", "image/gif", "image/heic", "image/heif"} {
		if !slices.Contains(out.ReadFormats, mime) {
			panic("native image read capability missing: " + mime)
		}
		if mime != "image/png" && slices.Contains(out.WriteFormats, mime) {
			panic("unverified native image write capability claimed: " + mime)
		}
	}
}

func runFixture(mode string, entry fixture, client *api.Client, root string, count int) (check, int) {
	stop := publish(mode, entry)
	defer stop()
	board, err := nativeboard.New()
	must(err)
	snapshot, readErr := board.Read()
	item := check{MIME: entry.mime, SourceHash: hash(entry.data)}
	if entry.bad {
		var imageErr *imagecapture.Error
		if !errors.As(readErr, &imageErr) || imageErr.Code != imagecapture.InvalidArgument {
			panic(fmt.Sprintf("wrong-container result: %v", readErr))
		}
		item.Error = string(imageErr.Code)
	} else {
		must(readErr)
		if len(snapshot.Files) != 0 || len(snapshot.Parts) != 1 || snapshot.Parts[0].Format != entry.mime {
			panic("wrong native snapshot for " + entry.mime)
		}
		item.BoardHash = hash(snapshot.Parts[0].Data)
		if item.BoardHash != item.SourceHash {
			panic("native clipboard bytes changed")
		}
	}
	if client == nil {
		return item, count
	}
	return verifyHistory(client, root, entry, item, count)
}

func publish(mode string, entry fixture) func() {
	if mode == "x11" {
		cmd := exec.Command("xclip", "-selection", "clipboard", "-target", entry.mime, "-quiet")
		cmd.Stdin, cmd.Stderr = bytes.NewReader(entry.data), os.Stderr
		must(cmd.Start())
		waitOffer(mode, entry.mime)
		return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	}
	_, err := clipboard.WriteAll(context.Background(), clipboard.Item{
		Format: clipboard.Register(entry.mime), Bytes: entry.data,
	})
	must(err)
	waitOffer(mode, entry.mime)
	return func() {}
}

func waitOffer(mode, mime string) {
	for range 40 {
		if offerReady(mode, mime) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	panic("clipboard owner did not publish selection")
}

func offerReady(mode, mime string) bool {
	if mode == "x11" {
		targets, err := exec.Command("xclip", "-selection", "clipboard", "-out", "-target", "TARGETS").Output()
		return err == nil && slices.Contains(strings.Fields(string(targets)), mime)
	}
	formats, err := clipboard.Formats(context.Background())
	if err != nil {
		return false
	}
	for _, format := range formats {
		if format.MIME() == mime {
			return true
		}
	}
	return false
}

func verifyHistory(client *api.Client, root string, entry fixture, item check, count int) (check, int) {
	if entry.bad {
		time.Sleep(1200 * time.Millisecond)
		if historyCount(client) != count {
			panic("invalid clipboard image entered history")
		}
		return item, count
	}
	history := awaitHistory(client, count+1)
	if history.Kind != "image" || len(history.Parts) != 1 || history.Parts[0].Kind != "representation" || history.Parts[0].MIME != entry.mime {
		panic("wrong history kind or MIME for " + entry.mime)
	}
	item.Kind, item.StoredMIME = history.Kind, history.Parts[0].MIME
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Use the daemon's real adapter. Read PNG independently of the Engine
	// and then verify that the original history representation is unchanged.
	must(client.UseHistory(ctx, history.ID))
	pasted, err := clipboard.Read(ctx, clipboard.FmtImage)
	must(err)
	_, err = png.Decode(bytes.NewReader(pasted))
	must(err)
	item.PasteHash = hash(pasted)
	part, err := client.HistoryContent(ctx, history.ID, 0)
	must(err)
	stored, err := io.ReadAll(part.ReadCloser)
	must(err)
	must(part.Close())
	item.HistoryHash = hash(stored)
	output := filepath.Join(root, fmt.Sprintf("export-%d", count+1))
	names, err := client.ExportHistory(ctx, history.ID, output)
	must(err)
	if len(names) != 1 {
		panic("history export part count")
	}
	exported, err := os.ReadFile(filepath.Join(output, names[0]))
	must(err)
	item.ExportHash = hash(exported)
	if item.HistoryHash != item.SourceHash || item.ExportHash != item.SourceHash {
		panic("history or export bytes changed")
	}
	return item, count + 1
}

func historyCount(client *api.Client) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	page, err := client.ListHistory(ctx, "", "")
	must(err)
	return len(page.Items)
}

func awaitHistory(client *api.Client, wanted int) api.HistoryItem {
	for range 100 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		page, err := client.ListHistory(ctx, "", "")
		cancel()
		if err == nil && len(page.Items) == wanted {
			return page.Items[0]
		}
		time.Sleep(100 * time.Millisecond)
	}
	panic("clipboard image did not enter history")
}

func hash(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
