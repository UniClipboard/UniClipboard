// Command role exercises the production role IPC with independent OS processes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
)

var buildTag = "v1"

func main() {
	role := flag.String("role", "helper", "role")
	command := flag.String("command", "", "command")
	flag.Parse()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := os.Getenv("UNIC_HOME")
	if *command != "" {
		var result any
		var err error
		switch *command {
		case "launch":
			result, err = desktopprocess.Launch(ctx, dir, "", desktopprocess.Role(*role))
		case "status":
			result, err = desktopprocess.Probe(ctx, dir, desktopprocess.Role(*role))
		case "probe-stale":
			_, perr := desktopprocess.Probe(ctx, dir, desktopprocess.Role(*role))
			result = map[string]any{"stale": errors.Is(perr, desktopprocess.ErrStaleBuild), "unavailable": errors.Is(perr, desktopprocess.ErrUnavailable), "error": fmt.Sprint(perr), "build": buildTag}
		case "retire-stale":
			retired, rerr := desktopprocess.RetireStale(ctx, dir, desktopprocess.Role(*role))
			result = map[string]any{"retired": retired, "error": "", "build": buildTag}
			if rerr != nil {
				result = map[string]any{"retired": retired, "error": rerr.Error(), "build": buildTag}
			}
		default:
			requested := strings.TrimPrefix(*command, "classify-")
			err = desktopprocess.Call(ctx, dir, desktopprocess.Role(*role), requested, nil, &result)
			if strings.HasPrefix(*command, "classify-") {
				result = map[string]any{"retryable_unavailable": errors.Is(err, desktopprocess.ErrUnavailable), "received_error": err != nil}
				err = nil
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return
	}
	// Native views can cancel their listener before releasing the role lock.
	if os.Getenv("UNIC_TEST_DELAY_VIEW_EXIT") == "1" && *role == "gui" {
		closing, stop := signal.NotifyContext(ctx, syscall.SIGTERM)
		defer stop()
		go func() {
			<-closing.Done()
			cancel()
			time.Sleep(300 * time.Millisecond)
			os.Exit(0)
		}()
	}
	done := make(chan struct{}, 1)
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Role(*role), func(_ context.Context, command string, _ json.RawMessage) (any, error) {
		if command == "retiring" {
			return nil, fmt.Errorf("role retirement underway: %w", desktopprocess.ErrUnavailable)
		}
		if command == "lookalike" {
			return nil, errors.New(desktopprocess.ErrUnavailable.Error())
		}
		if command == "close" {
			return desktopprocess.ReplyAfter(map[string]any{"pid": os.Getpid(), "command": command}, func() {
				cancel()
				select {
				case done <- struct{}{}:
				default:
				}
			}), nil
		}
		return map[string]any{"pid": os.Getpid(), "command": command}, nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer func() { _ = owner.Close() }()
	<-done
}
