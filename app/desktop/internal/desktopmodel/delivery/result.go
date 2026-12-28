package delivery

type Result uint8

const (
	Failed Result = iota
	Paused
	Unqueued
	Queued
	Cancelled
)
