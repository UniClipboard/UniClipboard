//go:build unic_e2e

package engine

func (e *Engine) DirectoryProbeCounts() (uint64, uint64) {
	return e.instance().DirectoryProbeCounts()
}

func (e *Engine) HoldDirectoryPreparation(hold bool) {
	e.instance().HoldDirectoryPreparation(hold)
}

func (e *Engine) HoldDirectoryStage(hold bool, stage string) {
	e.instance().HoldDirectoryStage(hold, stage)
}

// LANDirectCandidatesForE2E exposes only the count of introduced devices to
// the daemon fault fixture.
func (e *Engine) LANDirectCandidatesForE2E() int {
	return e.instance().LANDirectCandidatesForE2E()
}

// LANDirectCorruptPinForE2E leaves an introduced address intact and replaces
// its expected TLS pin with a different, well-formed pin.
func (e *Engine) LANDirectCorruptPinForE2E() bool {
	return e.instance().LANDirectCorruptPinForE2E()
}

// LANDirectHoldFileReceiptForE2E occupies the active inbound file control
// writer after offer admission. The returned action closes that connection
// and releases the slot. A subsequent result query can use a fresh connection.
func (e *Engine) LANDirectHoldFileReceiptForE2E() func() {
	return e.instance().LANDirectHoldFileReceiptForE2E()
}
