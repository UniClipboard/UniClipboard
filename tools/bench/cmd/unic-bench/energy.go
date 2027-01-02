package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/e2e/mobile/d5"
	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
)

type energyRun struct {
	Platform, Device, Source, Route          string
	BuildSHA256, TraceSHA256, ControlsSHA256 string
	Approved, Isolated, Nominal, NoCharging  bool
	Sender, Receiver                         string
	History                                  []d5.Entry
	Transfers                                []d5.Delivery
}

func energyD5(args []string, output io.Writer) error {
	if len(args) != 2 {
		return errors.New("expected energy-d5 export|verify PRIVATE_DIRECTORY")
	}
	dir := args[1]
	switch args[0] {
	case "export":
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
		for index := range 9 {
			image, err := d5.PNG(index + 2)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d.png", index+1)), image, 0o600); err != nil {
				return err
			}
		}
		return nil
	case "verify":
		var run energyRun
		if err := readData(filepath.Join(dir, "energy.json"), &run); err != nil {
			return errors.New("missing physical energy receipt")
		}
		if err := run.validate(); err != nil {
			return err
		}
		controls, err := os.ReadFile(filepath.Join(dir, "controls.txt"))
		if err != nil || len(bytes.TrimSpace(controls)) == 0 || d5.Digest(controls) != run.ControlsSHA256 {
			return errors.New("invalid control record")
		}
		trace, err := os.ReadFile(filepath.Join(dir, "meter.csv"))
		if err != nil || d5.Digest(trace) != run.TraceSHA256 {
			return errors.New("invalid meter trace")
		}
		joules, err := meterJoules(trace)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]any{"platform": run.Platform, "build": run.BuildSHA256, "route": run.Route, "controls": run.ControlsSHA256, "trace": run.TraceSHA256, "device_joules": joules})
	default:
		return errors.New("expected export or verify")
	}
}

func (run energyRun) validate() error {
	if (run.Platform != "ios" && run.Platform != "android") || run.Device != "physical" || run.Source != "external-meter-10hz" ||
		!run.Approved || !run.Isolated || !run.Nominal || !run.NoCharging || !digestPattern.MatchString(run.BuildSHA256) {
		return errors.New("controlled physical device and external meter required")
	}
	if !digestPattern.MatchString(run.Sender) || !digestPattern.MatchString(run.Receiver) || run.Sender == run.Receiver ||
		len(run.History) != 9 || len(run.Transfers) != 9 || run.Route != "direct" && run.Route != "derp" {
		return errors.New("invalid physical D5 endpoints or route")
	}
	var hashes strings.Builder
	for index, entry := range run.History {
		event := run.Transfers[index]
		if entry.Origin != run.Sender || !digestPattern.MatchString(entry.SHA256) || event.Target != run.Receiver ||
			event.Route != "p2p" || event.Path != run.Route || event.Status != "sent" || event.Receipt != "remote_received" {
			return errors.New("unconfirmed physical delivery")
		}
		hashes.WriteString(entry.SHA256 + "\n")
	}
	if d5.Digest([]byte(hashes.String())) != mobilebench.Expected("D5").SHA256 {
		return errors.New("wrong physical D5 history")
	}
	return nil
}

func meterJoules(trace []byte) (map[string]float64, error) {
	reader := csv.NewReader(bytes.NewReader(trace))
	header, err := reader.Read()
	if err != nil || len(header) != 3 || strings.Join(header, ",") != "start_ms,phase,mean_uw" {
		return nil, errors.New("invalid external meter header")
	}
	energy := map[string]float64{}
	for index := range 900 {
		phase := []string{"idle", "sync", "recovery"}[index/300]
		row, err := reader.Read()
		if err != nil || row[0] != strconv.Itoa(index*100) || row[1] != phase {
			return nil, errors.New("missing, late or mislabeled 100 ms interval")
		}
		power, err := strconv.ParseUint(row[2], 10, 32)
		if err != nil || power == 0 || power > 100_000_000 {
			return nil, errors.New("invalid physical meter reading")
		}
		energy[phase] += float64(power) / 1e7
	}
	if _, err := reader.Read(); err != io.EOF {
		return nil, errors.New("unexpected meter samples")
	}
	return energy, nil
}
