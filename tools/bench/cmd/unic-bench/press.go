package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
)

type dossier struct {
	Runs     []observation               `json:"unassessed"`
	Packages [][]mobilebench.PackageSize `json:"release_candidates"`
}

func press(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("press", flag.ContinueOnError)
	flags.SetOutput(stderr)
	machine := flags.Bool("json", false, "print export directory as JSON")
	var runs, sizes []string
	flags.Func("run", "standard paired mobile run directory", func(dir string) error {
		if dir == "" {
			return errors.New("empty run path")
		}
		runs = append(runs, dir)
		return nil
	})
	flags.Func("size", "one or two comma-separated release receipts", func(paths string) error {
		if paths == "" || strings.Count(paths, ",") > 1 || strings.HasPrefix(paths, ",") || strings.HasSuffix(paths, ",") {
			return errors.New("expected RECEIPT[,RECEIPT]")
		}
		sizes = append(sizes, paths)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &exitError{exitUsage, err}
	}
	if flags.NArg() != 0 || len(runs)+len(sizes) == 0 {
		return &exitError{exitUsage, errors.New("press requires --run DIR or --size RECEIPT[,RECEIPT]")}
	}
	var data dossier
	for _, dir := range runs {
		run, err := verifyRun(filepath.Clean(dir))
		if err != nil {
			return &exitError{exitIncompatible, err}
		}
		data.Runs = append(data.Runs, run)
	}
	for _, paths := range sizes {
		var group []mobilebench.PackageSize
		for path := range strings.SplitSeq(paths, ",") {
			item, err := mobilebench.MeasurePackage(path)
			if err != nil {
				return &exitError{exitIncompatible, err}
			}
			group = append(group, item)
		}
		if len(group) == 2 && !group[0].Comparable(group[1]) {
			return &exitError{exitIncompatible, errors.New("incompatible release packages")}
		}
		data.Packages = append(data.Packages, group)
	}
	dir, err := data.export(filepath.Join(".artifacts", "mobile-performance"))
	if err != nil {
		return err
	}
	if *machine {
		return json.NewEncoder(stdout).Encode(map[string]any{"artifacts": map[string]string{"directory": dir}, "verdict": "unassessed"})
	}
	_, err = fmt.Fprintln(stdout, dir)
	return err
}

func (data dossier) export(root string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	parent, err := os.MkdirTemp(root, "export-")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(parent, "press")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	if err := writeData(filepath.Join(dir, "evidence.json"), data); err != nil {
		return "", err
	}
	var text strings.Builder
	text.WriteString("# 移动端版本对照 · 团队审阅稿\n\n仅描述本次观测，未评估（unassessed），不能据此宣称已证实性能提升。各组独立，发布包与模拟器开发包可能来自不同提交。NOT_RUN 表示没有对应证据。\n\n")
	text.WriteString("## 发布候选包\n\n原包按文件实测，每版一份，1 MiB = 1,048,576 bytes。安装与下载为指定机型的人工转录估算，未经商店复核。差值为后者减前者。\n\n")
	if len(data.Packages) == 0 {
		text.WriteString("NOT_RUN\n\n")
	}
	for index, group := range data.Packages {
		writeSizes(&text, index, group)
	}
	text.WriteString("## 模拟器观测\n\n每版排除一次预热。表中为中位数和最小至最大值，变化按中位数计算。Footprint 是宿主进程物理内存，RSS 仅供诊断。Android PSS 为前台比例分摊内存。可见指主页出现，可交互指成功打开菜单。结果包含自动化开销，不代表真机。真机性能 NOT_RUN。\n\n")
	if len(data.Runs) == 0 {
		text.WriteString("NOT_RUN\n\n")
	}
	for index, run := range data.Runs {
		run.write(&text, index)
	}
	text.WriteString("## 复核\n\n按表中索引查阅 evidence.json 的构建、提交、哈希及统计。用原报告目录的 SHA256SUMS 摘要定位输入，核对 base 和 candidate 下的场景、轮次、raw 与 samples.json。原包按发布回执摘要和文件摘要核验。勿转发原始资料。\n")
	if err := os.WriteFile(filepath.Join(dir, "简报.md"), []byte(text.String()), 0o600); err != nil {
		return "", err
	}
	return dir, checksums(dir)
}

func writeSizes(text *strings.Builder, index int, group []mobilebench.PackageSize) {
	first := group[0]
	variant := map[string]string{"apk": "Android 直装 APK", "ipa": "iOS 设备 IPA", "aab": "Android Play AAB（arm64-v8a、x86_64）"}
	fmt.Fprintf(text, "### %s · %s · `release_candidates[%d]`\n\n", variant[first.Format], first.Arch, index)
	text.WriteString("| 版本（构建） | 原包 | 设备安装估算 | 下载估算 | 来源与设备 |\n|---|---:|---:|---:|---|\n")
	var before [3]int64
	for number, item := range group {
		values := [3]int64{item.Artifact.Bytes}
		source := "发布回执"
		if delivery := item.Delivery; delivery != nil {
			values[1], values[2] = delivery.Install, delivery.Download
			source += " / " + delivery.Source + " " + delivery.Device + " " + delivery.OS
		}
		fmt.Fprintf(text, "| %s (%d) |", item.Version, item.Build)
		for slot, value := range values {
			switch {
			case value == 0:
				text.WriteString(" NOT_RUN |")
			case number > 0 && before[slot] > 0:
				fmt.Fprintf(text, " %.3f MiB (%+d bytes, %+.2f%%) |", float64(value)/(1<<20), value-before[slot], 100*(float64(value)/float64(before[slot])-1))
			default:
				fmt.Fprintf(text, " %.3f MiB |", float64(value)/(1<<20))
			}
		}
		fmt.Fprintf(text, " %s |\n", source)
		before = values
	}
	text.WriteString("\n")
	if len(group) == 1 {
		text.WriteString("另一版本原包 NOT_RUN，无法计算跨版差值。\n\n")
	}
}

func (run observation) write(text *strings.Builder, index int) {
	base, candidate := run.Base.Scenarios[0], run.Candidate.Scenarios[0]
	scene := map[string]string{"D0": "欢迎页", "D1": "空主页", "D2": "400 条文本和 100 张图片"}
	fmt.Fprintf(text, "### %s %s · %s · `unassessed[%d]`\n\n%s · %s · 每版 %d 轮，基线与候选均为 Release 开发包。\n\n", base.Dataset, scene[base.Dataset], base.ID, index, base.Track, run.Base.Environment.OSVersion, base.Rounds)
	fmt.Fprintf(text, "基线 `%s`（%s），候选 `%s`（%s）。\n\n", run.Base.RunID, run.Base.MobileBuild.Commit[:12], run.Candidate.RunID, run.Candidate.MobileBuild.Commit[:12])
	text.WriteString("| 指标 | 单位 | 基线 | 候选 | 变化 |\n|---|---|---:|---:|---:|\n")
	for _, diff := range run.Diffs {
		change := "基线为零"
		if diff.Change != nil {
			change = fmt.Sprintf("%+.2f%%", *diff.Change)
		}
		fmt.Fprintf(text, "| %s | %s | %s | %s | %s |\n", labels.Replace(diff.Name), diff.Unit, spread(base.Metrics[diff.Name]), spread(candidate.Metrics[diff.Name]), change)
	}
	text.WriteString("\n")
}

var labels = strings.NewReplacer("phys_footprint_", "Footprint ", "rss_", "RSS ", "restart_", "重启", "resume_", "恢复", "visible_ms", "可见", "interactive_ms", "可交互", "30_35s", "30–35 秒", "5_7s", "5–7 秒", "20s", "20 秒", "package_pss_", "全包 PSS ", "ui_pss_", "界面 PSS ", "sync_pss_", "同步 PSS ", "rendered_frames", "渲染帧数", "janky_pct", "卡顿帧占比", "frame_p50_ms", "帧耗时中位数", "hitch_ms_per_second", "每秒卡顿时间")

func spread(value report.Distribution) string {
	return fmt.Sprintf("%.2f [%.2f, %.2f]", value.Median, value.Min, value.Max)
}
