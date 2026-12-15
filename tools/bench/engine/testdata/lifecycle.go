package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

type broken struct{}

func (broken) Spec() plugin.Spec {
	return plugin.Spec{ID: "example.broken", Version: "1", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}
}
func (broken) Init(context.Context, plugin.Host, plugin.Config) error { return errors.New("fixture") }
func (broken) Start(context.Context) error                            { panic("start after failed init") }
func (broken) Close(context.Context) error                            { return nil }
func (broken) Process(context.Context, plugin.ProcessContext) error {
	panic("processed after failed init")
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root, err := os.MkdirTemp("", "engine-reopen-")
	must(err)
	defer func() { must(os.RemoveAll(root)) }()
	for _, stage := range []string{"inbox", "unic.db", "history", "identity", "plugin", "cache"} {
		dir := filepath.Join(root, stage)
		must(os.Mkdir(dir, 0o700))
		o := engine.Options{DataDir: dir}
		file := filepath.Join(dir, stage)
		switch stage {
		case "plugin":
			o.Plugins = []api.PluginInstance{{Plugin: broken{}}}
		case "unic.db":
			must(os.Mkdir(file, 0o700))
		default:
			must(os.WriteFile(file, nil, 0o600))
			if stage == "cache" {
				o.CacheDir = file
			}
		}
		e, err := engine.New(ctx, o)
		if e != nil || err == nil {
			panic(stage)
		}
		if stage != "plugin" {
			must(os.Remove(file))
		}
		o = engine.Options{DataDir: dir}
		e, err = engine.New(ctx, o)
		must(err)
		if second, err := engine.New(ctx, o); second != nil || err == nil {
			panic("profile lock missing")
		}
		must(e.Close(ctx))
		must(e.Close(ctx))
		e, err = engine.New(ctx, o)
		must(err)
		runtime.GC()
		time.Sleep(70 * time.Millisecond)
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		fmt.Printf("reopen=%s heap_bytes=%d goroutines=%d\n", stage, m.HeapAlloc, runtime.NumGoroutine())
		must(e.Close(ctx))
	}
}
