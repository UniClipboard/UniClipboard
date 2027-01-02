package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func (r *receipt) finish(dir string, runErr error) error {
	if r.Profile == "quick" {
		r.Verdict = "insufficient_evidence"
	}
	if runErr == nil {
		runErr = r.publish(dir)
	}
	r.Complete = runErr == nil
	r.Artifacts["checksums"] = filepath.Join(dir, "SHA256SUMS")
	err := errors.Join(runErr, writeData(r.Artifacts["manifest"], r), checksums(dir))
	if err == nil && r.Verdict == "regression" {
		return &exitError{exitRegression, errors.New("benchmark regression")}
	}
	return err
}

func (r *receipt) summarize(dir, side string) (*report.Report, error) {
	rep, err := r.aggregate(dir, side)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, side+".json")
	r.Artifacts[side] = path
	return rep, report.WriteJSON(path, rep)
}

func (r *receipt) aggregate(dir, side string) (*report.Report, error) {
	id := r.Sources[side]
	rep := &report.Report{SchemaVersion: report.SchemaVersion, RunID: filepath.Base(dir) + "-" + side, Harness: id.Harness, InputHash: id.Hash, GeneratedAtUTC: time.Now().UTC().Format(time.RFC3339), Preset: r.Profile, Environment: report.EnvironmentInfo{OS: r.OS, HostArch: r.Arch, GoVersion: r.Go, GitCommit: id.Commit}}
	for _, w := range r.Work {
		if mobilebench.IsMobile(w.ID) {
			build := r.Mobile.Builds[side]
			rep.MobileBuild = &build
			if w.ID != mobilebench.ID {
				expected := mobilebench.Expected(w.Dataset)
				rep.Fixture = report.FixtureInfo{Preset: w.Dataset, ManifestSHA256: expected.SHA256, TextCount: expected.Texts, ImageCount: expected.Images}
			}
			rep.Environment.OSVersion = r.Mobile.Host + "/" + r.Mobile.Runtime + "/" + r.Mobile.Model
			if mobilebench.Sync(w.ID) {
				rep.Environment.OSVersion += "/" + r.Mobile.Route
			}
			if r.Mobile.Display != "" {
				rep.Environment.OSVersion += "/" + r.Mobile.Display
			}
		}
		rounds := make([][]sample.Metric, w.Repetitions)
		for i := range rounds {
			data, err := os.ReadFile(filepath.Join(dir, side, w.ID, strconv.Itoa(i+1), "samples.json"))
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &rounds[i]); err != nil {
				return nil, err
			}
		}
		metrics, err := report.Pool(rounds)
		if err != nil {
			return nil, err
		}
		rep.Scenarios = append(rep.Scenarios, report.ScenarioResult{ID: w.ID, Track: w.Track, Dataset: w.Dataset, Status: "PASS", Rounds: w.Repetitions, Metrics: metrics})
	}
	if _, err := report.GateFindings(rep); err != nil {
		return nil, err
	}
	return rep, nil
}

func (r *receipt) publish(dir string) error {
	candidate, err := r.summarize(dir, "candidate")
	if err != nil {
		return err
	}
	opts := report.HTMLOptions{Reports: []*report.Report{candidate}}
	md := report.RenderMarkdown(candidate)
	if r.Base == "" && slices.ContainsFunc(r.Work, workload.Fixed) {
		r.Findings, err = report.GateFindings(candidate)
		if err != nil {
			return err
		}
		r.Verdict = "within_limits"
		for _, w := range r.Work {
			if w.ID == report.ClipboardLatency {
				for _, name := range report.ClipboardObservations() {
					r.Unassessed = append(r.Unassessed, w.ID+"/"+name)
				}
			}
		}
		if len(r.Findings) > 0 {
			r.Verdict = "regression"
		}
	}
	if r.Base != "" {
		base, err := r.summarize(dir, "base")
		if err != nil {
			return err
		}
		cmp, err := report.Compare(base, candidate, report.CompareOptions{Budget: r.Budget})
		if err != nil {
			return err
		}
		r.Verdict, r.Findings, r.Unassessed = cmp.Verdict, cmp.Findings, cmp.Unassessed
		if cmp.Incompatible {
			return &exitError{exitIncompatible, errors.New(cmp.IncompatibilityReason)}
		}
		opts.Reports = []*report.Report{base, candidate}
		opts.Comparison = cmp
		md = report.RenderCompareMarkdown(cmp) + "\n" + report.RenderMarkdown(base) + "\n" + md
		r.Artifacts["comparison"] = filepath.Join(dir, "comparison.json")
		if err := writeData(r.Artifacts["comparison"], cmp); err != nil {
			return err
		}
	}
	r.Artifacts["markdown"] = filepath.Join(dir, "report.md")
	r.Artifacts["html"] = filepath.Join(dir, "report.html")
	if err := os.WriteFile(r.Artifacts["markdown"], []byte(md), 0o600); err != nil {
		return err
	}
	return report.WriteHTML(r.Artifacts["html"], opts)
}

func checksums(dir string) error {
	data, err := checksumData(dir)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), data, 0o600)
}

func checksumData(dir string) ([]byte, error) {
	var sums strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return errors.New("unexpected artifact type")
		}
		if path == filepath.Join(dir, "SHA256SUMS") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		if err := errors.Join(copyErr, f.Close()); err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(&sums, "%x  %s\n", h.Sum(nil), filepath.ToSlash(name))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return []byte(sums.String()), nil
}
