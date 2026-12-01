//go:build !bench_probe

package benchstartup

import "time"

func Now() time.Time          { return time.Time{} }
func Mark(Stage)              {}
func Record(Stage, time.Time) {}
