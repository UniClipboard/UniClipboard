package scenarios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
)

type clipboardDriver struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *json.Decoder
	env    []string
}

type clipboardPair struct{ sender, receiver *clipboardDriver }

func startClipboardPair(ctx context.Context, bin string) (*clipboardPair, error) {
	a, err := startDriver(ctx, bin)
	if err != nil {
		return nil, err
	}
	b, err := startDriver(ctx, bin)
	if err != nil {
		return nil, errors.Join(err, a.close())
	}
	pair := &clipboardPair{a, b}
	if a.env[0] == b.env[0] {
		return nil, errors.Join(errors.New("shared clipboard"), pair.close())
	}
	return pair, nil
}

func startDriver(ctx context.Context, bin string) (*clipboardDriver, error) {
	cmd := exec.CommandContext(ctx, bin, "automatic")
	if runtime.GOOS == "linux" {
		cmd = exec.CommandContext(ctx, "xvfb-run", "-a", bin, "automatic")
		cmd.Env = append(cmd.Environ(), "UNIC_MEMORY_XVFB=1", "WAYLAND_DISPLAY=", "XDG_RUNTIME_DIR=")
	}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &clipboardDriver{cmd: cmd, input: in, output: json.NewDecoder(out)}
	if err := d.decode(ctx, &d.env); err != nil || len(d.env) == 0 || d.env[0] == "DISPLAY=" {
		return nil, errors.Join(errors.New("private clipboard startup failed"), err, d.close())
	}
	return d, nil
}

func (d *clipboardDriver) decode(ctx context.Context, v any) error {
	wait, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.output.Decode(v) }()
	select {
	case err := <-done:
		return err
	case <-wait.Done():
		return wait.Err()
	}
}

func (d *clipboardDriver) request(ctx context.Context, index int) error {
	if err := json.NewEncoder(d.input).Encode(index); err != nil {
		return err
	}
	var result int
	if err := d.decode(ctx, &result); err != nil {
		return err
	}
	if result != index {
		return errors.New("clipboard index mismatch")
	}
	return nil
}

func (d *clipboardDriver) close() error {
	_ = d.input.Close()
	timer := time.AfterFunc(5*time.Second, func() { _ = d.cmd.Process.Kill() })
	defer timer.Stop()
	return d.cmd.Wait()
}

func (p *clipboardPair) close() error { return errors.Join(p.sender.close(), p.receiver.close()) }

func batchWork(p *clipboardPair, sender, receiver *http.Client, offset int) (func(context.Context) error, error) {
	if p == nil {
		images, err := imageBatch(offset, fixture.UnicdImageCount)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) error {
			_, err := transferImages(ctx, sender, receiver, images, offset)
			return err
		}, nil
	}
	return func(ctx context.Context) error {
		previous, err := latestHistoryID(ctx, receiver)
		if err != nil {
			return err
		}
		for i := range fixture.UnicdImageCount {
			index := offset + i + 1
			if err := p.sender.request(ctx, index); err != nil {
				return fmt.Errorf("copy %d: %w", index, err)
			}
			previous, err = waitApplied(ctx, receiver, previous)
			if err != nil {
				return fmt.Errorf("automatic copy %d: %w", index, err)
			}
			if err := p.receiver.request(ctx, -index); err != nil {
				return fmt.Errorf("verify peer clipboard %d: %w", index, err)
			}
		}
		return nil
	}, nil
}

// Observe the remote commit and dismissal before opening the OS clipboard.
// An external reader can otherwise compete with conditional write/readback.
func waitApplied(ctx context.Context, c *http.Client, previous string) (string, error) {
	var current string
	stage := "peer history"
	err := waitUntil(ctx, 25*time.Second, func() (bool, error) {
		id, err := latestHistoryID(ctx, c)
		if err != nil {
			return false, err
		}
		if id == "" || id == previous {
			return false, nil
		}
		current = id
		stage = "automatic application"
		var pending []json.RawMessage
		if err := doUnixJSON(ctx, c, http.MethodGet, "/v1/received", nil, &pending); err != nil {
			return false, err
		}
		return len(pending) == 0, nil
	})
	if err != nil {
		return "", fmt.Errorf("%s: %w", stage, err)
	}
	return current, nil
}

func enableBoards(ctx context.Context, clients ...*http.Client) error {
	for _, client := range clients {
		if err := doUnixJSON(ctx, client, http.MethodPost, "/v1/desktop/clipboard/enable?auto_lan_review_v1=1", nil, nil); err != nil {
			return fmt.Errorf("enable private clipboard: %w", err)
		}
	}
	return nil
}
