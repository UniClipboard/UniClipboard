package report

import (
	"html/template"
	"strings"
)

var benchmarkPage = template.Must(template.New("benchmark").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Benchmark results</title>
<style>body{font:15px system-ui;color:#192f41;margin:3vw}table{border-collapse:collapse;width:100%;font-variant-numeric:tabular-nums}td,th{padding:.5em;text-align:right;border-bottom:1px solid #ccd7de}th{position:sticky;top:0;background:#17374d;color:white}td:first-child,th:first-child{text-align:left}tr:nth-child(even){background:#eff6fa}small{color:#426784}code{overflow-wrap:anywhere}</style>
<h1>Benchmark results</h1>
{{with .Comparison}}<h2>{{.Verdict}}</h2>{{.IncompatibilityReason}}
{{range .Findings}}<p>{{.Scenario}} · {{.Metric}} · {{.Message}}</p>{{end}}
<table><tr><th>Metric<th>Base median<th>Candidate median<th>Assessment</tr>
{{range .MetricDiffs}}<tr><td>{{.Scenario}} / {{.Name}} ({{.Unit}})<td>{{.Base}}<td>{{.Candidate}}<td>{{.Assessment}}</tr>{{end}}</table>{{end}}
{{range .Reports}}<h2>{{.RunID}} · {{.Preset}}</h2><small>{{.Environment.OS}} / {{.Environment.HostArch}} · {{.Environment.GoVersion}} · {{.Environment.GitCommit}}</small>
<p>Input <code>{{.InputHash}}</code></p>
{{with .MemorySummary}}<p><strong>{{.}}</strong></p>{{end}}
{{with .ClipboardSummary}}<p><strong>{{.}}</strong></p>{{end}}
{{range .Scenarios}}<h3>{{.ID}} · {{.Track}} · {{.Dataset}}</h3>
<table><tr><th>Metric<th>Unit<th>Rounds<th>N<th>Minimum<th>Median<th>Maximum<th>P95<th>P99</tr>
{{range $name,$d:=.Metrics}}<tr><td>{{$name}}<td>{{$d.Unit}}<td>{{$d.Rounds}}<td>{{$d.Count}}<td>{{$d.Min}}<td>{{$d.Median}}<td>{{$d.Max}}<td>{{with $d.P95}}{{.}}{{else}}—{{end}}<td>{{with $d.P99}}{{.}}{{else}}—{{end}}</tr>{{end}}</table>
{{end}}{{end}}</html>`))

func observationHTML(opts HTMLOptions) (string, error) {
	var b strings.Builder
	err := benchmarkPage.Execute(&b, opts)
	return b.String(), err
}
