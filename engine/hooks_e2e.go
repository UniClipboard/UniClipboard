//go:build unic_e2e

package engine

func (e *Engine) DirectoryProbeCounts() (uint64, uint64) {
	return e.sub.DirectoryProbeCounts()
}

func (e *Engine) HoldDirectoryPreparation(hold bool) {
	e.sub.HoldDirectoryPreparation(hold)
}

func (e *Engine) HoldDirectoryStage(hold bool, stage string) {
	e.sub.HoldDirectoryStage(hold, stage)
}

// LANDirectCandidatesForE2E counts approved LAN primaries, excluding discovery hints.
func (e *Engine) LANDirectCandidatesForE2E() int { return len(e.deliv.Nearby.Snapshot()) }

// LANDirectCorruptPinForE2E changes only the next file offer's data certificate pin.
func (e *Engine) LANDirectCorruptPinForE2E() bool { return e.deliv.LANDirectCorruptPinForE2E() }

// LANDirectHoldFileReceiptForE2E occupies the active inbound file control
// writer after offer admission. The returned action closes that connection
// and releases the slot. A subsequent result query can use a fresh connection.
func (e *Engine) LANDirectHoldFileReceiptForE2E() func() {
	return e.deliv.LANDirectHoldFileReceiptForE2E()
}
