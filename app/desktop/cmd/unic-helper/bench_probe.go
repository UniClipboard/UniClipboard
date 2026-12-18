//go:build bench_probe

package main

import host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"

func init() { host.StartBenchProbe(nil) }
