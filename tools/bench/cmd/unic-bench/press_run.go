package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

type observation struct {
	Checksums string              `json:"checksums_sha256"`
	Base      *report.Report      `json:"base"`
	Candidate *report.Report      `json:"candidate"`
	Diffs     []report.MetricDiff `json:"metrics"`
}

func readData(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func verifyRun(dir string) (observation, error) {
	var result observation
	manifest, digest, err := checkedManifest(dir)
	if err != nil {
		return result, err
	}
	result.Checksums = digest
	if err := manifest.replay(dir); err != nil {
		return result, err
	}
	return verifyComparison(dir, manifest, result)
}

func checkedManifest(dir string) (receipt, string, error) {
	var manifest receipt
	sums, err := checksumData(dir)
	if err != nil {
		return manifest, "", err
	}
	expected, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil || !bytes.Equal(expected, sums) {
		return manifest, "", errors.New("run checksum mismatch")
	}
	err = readData(filepath.Join(dir, "manifest.json"), &manifest)
	return manifest, fmt.Sprintf("%x", sha256.Sum256(sums)), err
}

func verifyComparison(dir string, manifest receipt, result observation) (observation, error) {
	var err error
	result.Base, err = manifest.verifySide(dir, "base")
	if err != nil {
		return result, err
	}
	result.Candidate, err = manifest.verifySide(dir, "candidate")
	if err != nil {
		return result, err
	}
	if !matchingWorkloads(result.Base, result.Candidate) || result.Base.MobileBuild.Commit == result.Candidate.MobileBuild.Commit ||
		result.Base.MobileBuild.SHA256 == result.Candidate.MobileBuild.SHA256 {
		return result, errors.New("need distinct matched mobile builds")
	}
	comparison, err := report.Compare(result.Base, result.Candidate, report.CompareOptions{Budget: manifest.Budget})
	if err != nil || comparison.Incompatible {
		return result, errors.New("incompatible mobile reports")
	}
	var saved report.CompareResult
	if err := readData(filepath.Join(dir, "comparison.json"), &saved); err != nil {
		return result, err
	}
	if !reflect.DeepEqual(comparison, &saved) || comparison.Verdict != manifest.Verdict ||
		!slices.Equal(comparison.Unassessed, manifest.Unassessed) || len(manifest.Findings) != 0 {
		return result, errors.New("comparison differs from replay")
	}
	result.Diffs = comparison.MetricDiffs
	return result, nil
}

var runName = regexp.MustCompile(`^run-\d+$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var revisionPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

func (manifest *receipt) replay(dir string) error {
	lab := manifest.Mobile
	if !runName.MatchString(filepath.Base(dir)) || manifest.Version != 1 || !manifest.Complete || manifest.Profile != "standard" ||
		len(manifest.Skipped) != 0 || len(manifest.Work) != 1 || len(manifest.Sources) != 2 ||
		lab == nil || len(lab.Builds) != 2 || !lab.Cleaned ||
		lab.Power != "AC" || lab.Thermal != "nominal" || lab.Host == "" || lab.Model == "" || lab.Runtime == "" {
		return errors.New("need a complete standard mobile pair")
	}
	work := manifest.Work[0]
	if !mobilebench.IsMobile(work.ID) || (!mobilebench.Android(work.ID) && !lab.ClipboardIsolated) || !slices.Equal(manifest.Completed, []string{work.ID}) ||
		(lab.Scenario != "" && lab.Scenario != work.ID) || work.Warmups != 1 || work.Repetitions < 3 ||
		len(manifest.Order)/2-1 != work.Repetitions || len(manifest.Order)%2 != 0 {
		return errors.New("invalid scenario or round count")
	}
	lab.Scenario = work.ID
	if mobilebench.Sync(work.ID) && lab.Profile != manifest.Profile {
		return errors.New("wrong D5 profile")
	}
	sides := []string{"base", "candidate"}
	for index, name := range manifest.Order {
		side := sides[(index+index/2)%2]
		if name != fmt.Sprintf("%s/%s/%d", side, work.ID, index/2) {
			return errors.New("invalid paired order")
		}
		if err := manifest.verifyRound(dir, name, side); err != nil {
			return err
		}
	}
	return nil
}

func (manifest *receipt) verifyRound(dir, name, side string) error {
	path := filepath.Join(dir, name)
	lab := manifest.Mobile
	values, err := lab.Replay(side, filepath.Join(path, "raw"))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var saved []sample.Metric
	if err := readData(filepath.Join(path, "samples.json"), &saved); err != nil || !reflect.DeepEqual(values, saved) {
		return fmt.Errorf("%s: samples differ from raw observations", name)
	}
	return nil
}

func (manifest *receipt) verifySide(dir, side string) (*report.Report, error) {
	source, build := manifest.Sources[side], manifest.Mobile.Builds[side]
	if build.Commit != source.Commit || source.WorkingTree || !digestPattern.MatchString(source.Hash) || !digestPattern.MatchString(source.Harness) ||
		!revisionPattern.MatchString(source.Commit) || !digestPattern.MatchString(build.SHA256) || build.Version == "" || build.Number == "" || build.Name == "" {
		return nil, errors.New("missing immutable build identity")
	}
	got, err := manifest.aggregate(dir, side)
	if err != nil {
		return nil, err
	}
	saved, err := report.ReadJSON(filepath.Join(dir, side+".json"))
	if err != nil {
		return nil, err
	}
	got.GeneratedAtUTC = saved.GeneratedAtUTC
	if _, err := time.Parse(time.RFC3339, got.GeneratedAtUTC); err != nil || !reflect.DeepEqual(saved, got) {
		return nil, fmt.Errorf("%s: report differs from replay", side)
	}
	return got, nil
}
