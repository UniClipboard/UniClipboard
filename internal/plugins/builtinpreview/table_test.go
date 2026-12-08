package builtinpreview

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/plugin"
)

func TestCSVPreviewUTF8BOMAndDelimiter(t *testing.T) {
	content := "\xEF\xBB\xBFname;latency_ms;status\nlan_direct;14.2;ok\nquic_relay;62.8;ok\n"
	src := &archiveTestSource{
		parts: []plugin.ActionPart{{Name: "bench.csv", File: true, Size: int64(len(content))}},
		data:  [][]byte{[]byte(content)},
	}
	out, ok, err := (csvPreviewProvider{}).Enrich(
		context.Background(),
		plugin.Item{Type: "files"},
		src,
		Settings{}.resolve(),
		false,
	)
	if err != nil || !ok {
		t.Fatalf("Enrich err=%v ok=%v", err, ok)
	}
	tp, ok := ParseTablePreview(out.annotation.PayloadJSON)
	if !ok {
		t.Fatalf("ParseTablePreview failed")
	}
	if tp.Format != "CSV" || tp.Delimiter != ";" || tp.TotalCols != 3 || tp.TotalRows != 2 {
		t.Fatalf("unexpected CSV preview: %+v", tp)
	}
	if tp.Headers[0] != "name" || tp.Rows[0][1] != "14.2" {
		t.Fatalf("unexpected headers/rows: %+v", tp)
	}
}

func TestCSVPreviewTruncatesLargeFile(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("id,value\n")
	for range 6000 {
		sb.WriteString("row,12345678901234567890\n")
	}
	raw := []byte(sb.String())
	src := &archiveTestSource{
		parts: []plugin.ActionPart{{Name: "big.csv", File: true, Size: int64(len(raw))}},
		data:  [][]byte{raw},
	}
	out, ok, err := (csvPreviewProvider{}).Enrich(
		context.Background(),
		plugin.Item{Type: "files"},
		src,
		Settings{}.resolve(),
		false,
	)
	if err != nil || !ok {
		t.Fatalf("Enrich err=%v ok=%v", err, ok)
	}
	tp, ok := ParseTablePreview(out.annotation.PayloadJSON)
	if !ok {
		t.Fatalf("ParseTablePreview failed")
	}
	if len(tp.Rows) != maxTableRows || !tp.Truncated || !tp.EstimatedRows || tp.TotalRows <= maxTableRows {
		t.Fatalf("expected truncated estimated preview, got: %+v", tp)
	}
}

func TestXLSXPreviewStreaming(t *testing.T) {
	xlsxData := makeTestZip(t, map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheets>
    <sheet name="Summary" sheetId="1"/>
    <sheet name="Details" sheetId="2"/>
  </sheets>
</workbook>`,
		"xl/sharedStrings.xml": `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>Transport</t></si>
  <si><t>Latency</t></si>
  <si><t>LAN</t></si>
  <si><t>Relay</t></si>
</sst>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="inlineStr"><is><t>Active</t></is></c></row>
    <row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>14.2</v></c><c r="C2" t="b"><v>1</v></c></row>
    <row r="3"><c r="A3" t="s"><v>3</v></c><c r="B3"><v>62.8</v></c><c r="C3" t="b"><v>0</v></c></row>
  </sheetData>
</worksheet>`,
	})

	src := &archiveTestSource{
		parts:    []plugin.ActionPart{{Name: "report.xlsx", File: true, Size: int64(len(xlsxData))}},
		data:     [][]byte{xlsxData},
		readerAt: true,
	}
	out, ok, err := (spreadsheetPreviewProvider{}).Enrich(
		context.Background(),
		plugin.Item{Type: "files"},
		src,
		Settings{}.resolve(),
		false,
	)
	if err != nil || !ok {
		t.Fatalf("Enrich err=%v ok=%v", err, ok)
	}
	tp, ok := ParseTablePreview(out.annotation.PayloadJSON)
	if !ok {
		t.Fatalf("ParseTablePreview failed")
	}
	if tp.Format != "XLSX" || tp.ActiveSheet != "Summary" || len(tp.Sheets) != 2 {
		t.Fatalf("unexpected sheets: %+v", tp)
	}
	if len(tp.Headers) != 3 || tp.Headers[0] != "Transport" || tp.Headers[2] != "Active" {
		t.Fatalf("unexpected headers: %+v", tp.Headers)
	}
	if len(tp.Rows) != 2 || tp.Rows[0][0] != "LAN" || tp.Rows[0][1] != "14.2" || tp.Rows[0][2] != "TRUE" {
		t.Fatalf("unexpected row 0: %+v", tp.Rows)
	}
	if tp.Rows[1][0] != "Relay" || tp.Rows[1][2] != "FALSE" {
		t.Fatalf("unexpected row 1: %+v", tp.Rows)
	}
}

func TestXLSXPreviewResolvesWorkbookRelsTarget(t *testing.T) {
	xlsxData := makeTestZip(t, map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
          xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets>
    <sheet name="Overview" sheetId="3" r:id="rId3"/>
    <sheet name="Raw" sheetId="1" r:id="rId1"/>
  </sheets>
</workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rId3" Target="worksheets/sheet3.xml"/>
</Relationships>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>WrongSheet</t></is></c></row></sheetData>
</worksheet>`,
		"xl/worksheets/sheet3.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>RightSheet</t></is></c></row></sheetData>
</worksheet>`,
	})

	src := &archiveTestSource{
		parts:    []plugin.ActionPart{{Name: "reordered.xlsx", File: true, Size: int64(len(xlsxData))}},
		data:     [][]byte{xlsxData},
		readerAt: true,
	}
	out, ok, err := (spreadsheetPreviewProvider{}).Enrich(
		context.Background(),
		plugin.Item{Type: "files"},
		src,
		Settings{}.resolve(),
		false,
	)
	if err != nil || !ok {
		t.Fatalf("Enrich err=%v ok=%v", err, ok)
	}
	tp, ok := ParseTablePreview(out.annotation.PayloadJSON)
	if !ok {
		t.Fatalf("ParseTablePreview failed")
	}
	if tp.ActiveSheet != "Overview" || len(tp.Headers) != 1 || tp.Headers[0] != "RightSheet" {
		t.Fatalf("expected Overview/RightSheet via workbook.xml.rels, got: %+v", tp)
	}
}

func TestXLSXPreviewMissingSharedStringsDegradesToSheetsOnly(t *testing.T) {
	xlsxData := makeTestZip(t, map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheets>
    <sheet name="Q4" sheetId="1"/>
    <sheet name="Appendix" sheetId="2"/>
  </sheets>
</workbook>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1"><v>42</v></c></row>
  </sheetData>
</worksheet>`,
	})

	src := &archiveTestSource{
		parts:    []plugin.ActionPart{{Name: "degraded.xlsx", File: true, Size: int64(len(xlsxData))}},
		data:     [][]byte{xlsxData},
		readerAt: true,
	}
	out, ok, err := (spreadsheetPreviewProvider{}).Enrich(
		context.Background(),
		plugin.Item{Type: "files"},
		src,
		Settings{}.resolve(),
		false,
	)
	if err != nil || !ok {
		t.Fatalf("Enrich err=%v ok=%v", err, ok)
	}
	tp, ok := ParseTablePreview(out.annotation.PayloadJSON)
	if !ok {
		t.Fatalf("ParseTablePreview failed")
	}
	if len(tp.Headers) != 0 || len(tp.Rows) != 0 || !tp.Truncated || len(tp.Sheets) != 2 {
		t.Fatalf("expected sheet-list-only degraded preview, got: %+v", tp)
	}
}

func TestPerTypeSwitchesDisableProviders(t *testing.T) {
	off := false
	p, err := New(Settings{
		OTPPreview:         &off,
		ColorPreview:       &off,
		JSONPreview:        &off,
		QRPreview:          &off,
		CSVPreview:         &off,
		SpreadsheetPreview: &off,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Text item with color should skip when ColorPreview is disabled.
	textCtx := &mockEnrichCtx{item: plugin.Item{Type: "text", Text: "#2B7FFF"}}
	if err := p.Enrich(context.Background(), textCtx); err != nil {
		t.Fatalf("Enrich color: %v", err)
	}
	if textCtx.res.Status != plugin.EnrichStatusSkipped {
		t.Fatalf("color status = %q, want skipped", textCtx.res.Status)
	}

	// CSV file should skip without opening when CSVPreview is disabled.
	opened := false
	csvCtx := &mockEnrichCtx{
		item:  plugin.Item{Type: "files"},
		parts: []plugin.ActionPart{{Name: "a.csv", File: true, Size: 10}},
		reader: func(_ int) (io.ReadCloser, error) {
			opened = true
			return io.NopCloser(bytes.NewReader([]byte("a,b\n1,2\n"))), nil
		},
	}
	if err := p.Enrich(context.Background(), csvCtx); err != nil {
		t.Fatalf("Enrich csv: %v", err)
	}
	if opened || csvCtx.res.Status != plugin.EnrichStatusSkipped {
		t.Fatalf("csv opened=%v status=%q, want false/skipped", opened, csvCtx.res.Status)
	}
}
