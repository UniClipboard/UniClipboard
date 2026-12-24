package plugins

import (
	"time"
)

const PairTimeout = 95 * time.Second

type PairResult uint8

const (
	Paired PairResult = iota
	InvalidCode
	AlreadyPaired
	CannotResume
	PairFailed
)
