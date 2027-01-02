package main

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
)

func TestPhysicalMeter(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := energyD5([]string{"export", dir}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var trace bytes.Buffer
	trace.WriteString("start_ms,phase,mean_uw\n")
	for index := range 900 {
		fmt.Fprintf(&trace, "%d,%s,1000000\n", index*100, []string{"idle", "sync", "recovery"}[index/300])
	}
	joules, err := meterJoules(trace.Bytes())
	if err != nil || math.Abs(joules["sync"]-30) > 1e-8 {
		t.Fatal("incorrect integral")
	}
	if _, err := meterJoules(bytes.Replace(trace.Bytes(), []byte("100,idle"), []byte("200,idle"), 1)); err == nil {
		t.Fatal("accepted a missing sample")
	}
	controls := []byte("synthetic test")
	run := energyRun{
		Platform: "ios", Device: "physical", Source: "external-meter-10hz", Route: "direct",
		BuildSHA256: d5.Digest([]byte("build")), TraceSHA256: d5.Digest(trace.Bytes()), ControlsSHA256: d5.Digest(controls),
		Approved: true, Isolated: true, Nominal: true, NoCharging: true,
		Sender: d5.Digest([]byte("sender")), Receiver: d5.Digest([]byte("receiver")),
	}
	for index := range 9 {
		data, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%02d.png", index+1)))
		if err != nil {
			t.Fatal(err)
		}
		run.History = append(run.History, d5.Entry{Origin: run.Sender, SHA256: d5.Digest(data)})
		run.Transfers = append(run.Transfers, d5.Delivery{Target: run.Receiver, Status: "sent", Receipt: "remote_received", Route: "p2p", Path: "direct"})
	}
	for file, data := range map[string][]byte{"meter.csv": trace.Bytes(), "controls.txt": controls} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeData(filepath.Join(dir, "energy.json"), run); err != nil {
		t.Fatal(err)
	}
	if err := energyD5([]string{"verify", dir}, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"avd", "simulator"} {
		run.Device = device
		if run.validate() == nil {
			t.Fatal("accepted virtual device")
		}
	}
	run.Device, run.Source = "physical", "cpu"
	if run.validate() == nil {
		t.Fatal("accepted CPU proxy")
	}
}
