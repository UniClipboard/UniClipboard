//go:build windows || (unic_e2e && (darwin || linux))

package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

const (
	readerIdle      = 30 * time.Second
	readerTimeout   = 2 * time.Second
	maxReaderHeader = 16 << 20
)

// One pair of anonymous pipes per process. Each request includes the last
// service-owned UNC write. Only the child touches native read APIs.
type clipboardReader struct {
	mu     sync.Mutex
	child  *readerChild
	idle   *time.Timer
	closed bool
}

type readerChild struct {
	cmd      *exec.Cmd
	input    io.Writer
	output   io.Reader
	release  func()
	exited   chan struct{}
	exchange sync.WaitGroup
}

func startReader() (*readerChild, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "--role", "clipboard-reader")
	configureReader(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	release, err := attachReader(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	return &readerChild{cmd: cmd, input: in, output: out, release: release}, nil
}

// Keep the old generation until Wait confirms exit. A stuck kernel cleanup
// must not cause unbounded replacement processes.
func (r *clipboardReader) stopLocked() {
	if r.idle != nil {
		r.idle.Stop()
		r.idle = nil
	}
	p := r.child
	if p == nil || p.exited != nil {
		return
	}
	p.exited = make(chan struct{})
	go func() {
		defer close(p.exited)
		p.release()
		_ = p.cmd.Process.Kill()
		// Wait closes the pipes. Finish the outstanding exchange first.
		p.exchange.Wait()
		_ = p.cmd.Wait()
	}()
}

func (r *clipboardReader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.stopLocked()
	if r.child != nil {
		select {
		case <-r.child.exited:
		case <-time.After(readerTimeout):
		}
	}
}

func (r *clipboardReader) read(unc uint64) (clip.Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return clip.Snapshot{}, os.ErrClosed
	}
	if r.child != nil && r.child.exited != nil {
		select {
		case <-r.child.exited:
			r.child = nil
		default:
			return clip.Snapshot{}, context.DeadlineExceeded
		}
	}
	if r.idle != nil {
		r.idle.Stop()
		r.idle = nil
	}
	if r.child == nil {
		p, err := startReader()
		if err != nil {
			return clip.Snapshot{}, err
		}
		r.child = p
	}
	p := r.child
	type result struct {
		reply readerReply
		err   error
	}
	done := make(chan result, 1)
	p.exchange.Go(func() {
		var reply readerReply
		err := binary.Write(p.input, binary.LittleEndian, unc)
		if err == nil {
			err = reply.receive(p.output)
		}
		done <- result{reply, err}
	})
	select {
	case <-time.After(readerTimeout):
		r.stopLocked()
		return clip.Snapshot{}, context.DeadlineExceeded
	case res := <-done:
		if res.err != nil {
			r.stopLocked()
			return clip.Snapshot{}, res.err
		}
		var timer *time.Timer
		timer = time.AfterFunc(readerIdle, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.idle == timer {
				r.stopLocked()
			}
		})
		r.idle = timer
		return res.reply.snapshot()
	}
}

// Only metadata is JSON. Text and image representations are streamed as raw
// bytes to avoid base64 expansion and a second full-size message buffer.
type readerReply struct {
	OLEFile    *clip.OLEFileCopy `json:",omitempty"`
	Snapshot   clip.Snapshot
	Sizes      []int
	ImageError imagecapture.Code
	Failed     bool
}

func (reply readerReply) snapshot() (clip.Snapshot, error) {
	if reply.ImageError != "" {
		return clip.Snapshot{}, &imagecapture.Error{Code: reply.ImageError}
	}
	if reply.Failed {
		return clip.Snapshot{}, errors.New("clipboard read unavailable")
	}
	reply.Snapshot.OLEFile = reply.OLEFile
	return reply.Snapshot, nil
}

func (reply *readerReply) receive(in io.Reader) error {
	var size uint32
	if err := binary.Read(in, binary.LittleEndian, &size); err != nil {
		return err
	}
	if size > maxReaderHeader {
		return io.ErrUnexpectedEOF
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(in, data); err != nil {
		return err
	}
	if err := json.Unmarshal(data, reply); err != nil {
		return err
	}
	parts := reply.Snapshot.Parts
	if len(parts) != len(reply.Sizes) || len(parts) > 3 {
		return io.ErrUnexpectedEOF
	}
	for i, n := range reply.Sizes {
		if n < 0 || n > clip.MaxOriginalImageBytes {
			return io.ErrUnexpectedEOF
		}
		parts[i].Data = make([]byte, n)
		if _, err := io.ReadFull(in, parts[i].Data); err != nil {
			return err
		}
	}
	return nil
}

func sendReaderReply(out io.Writer, s clip.Snapshot, readErr error) error {
	reply := readerReply{Failed: readErr != nil}
	if imageErr, ok := errors.AsType[*imagecapture.Error](readErr); ok {
		reply.ImageError = imageErr.Code
	}
	if readErr == nil {
		reply.Snapshot = s
		reply.OLEFile = s.OLEFile
		reply.Snapshot.Parts = make([]clip.Part, len(s.Parts))
		for i, part := range s.Parts {
			reply.Snapshot.Parts[i].Format = part.Format
			reply.Sizes = append(reply.Sizes, len(part.Data))
		}
	}
	header, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if len(header) > maxReaderHeader {
		return io.ErrShortBuffer
	}
	if err := binary.Write(out, binary.LittleEndian, uint32(len(header))); err != nil {
		return err
	}
	if _, err := out.Write(header); err != nil {
		return err
	}
	for i := range reply.Sizes {
		if _, err := out.Write(s.Parts[i].Data); err != nil {
			return err
		}
	}
	return nil
}

func serveClipboardReader(read func(uint64) (clip.Snapshot, error)) error {
	for {
		var unc uint64
		if err := binary.Read(os.Stdin, binary.LittleEndian, &unc); err != nil {
			return err
		}
		snap, err := read(unc)
		if err := sendReaderReply(os.Stdout, snap, err); err != nil {
			return err
		}
	}
}
