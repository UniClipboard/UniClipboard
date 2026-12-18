//go:build !unic_client

package builtinpreview

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/plugin"
)

const (
	// TableAnnotation is the versioned Smart Preview annotation for tabular files (CSV/TSV/XLSX).
	TableAnnotation = "table_preview.v1"

	maxCSVPreviewBytes        = 64 << 10 // 64 KB sequential read cap for CSV/TSV
	maxXLSXFileBytes          = 32 << 20 // 32 MB cap for XLSX inspection
	maxXLSXWorkbookXMLBytes   = 256 << 10
	maxXLSXSheetXMLBytes      = 2 << 20 // stop streaming early after maxTableRows+1 anyway
	maxXLSXSharedStringsBytes = 2 << 20 // graceful degrade if sharedStrings.xml is huge
	maxTableRows              = 5       // data rows (excluding header)
	maxTableCols              = 8       // columns persisted per row
	maxTableSheets            = 12      // sheet names persisted for XLSX
	maxTableCellRunes         = 64
)

// TablePreview holds lightweight tabular preview metadata for CSV, TSV, and XLSX files.
type TablePreview struct {
	Filename      string     `json:"filename,omitempty"`
	Format        string     `json:"format"`
	Delimiter     string     `json:"delimiter,omitempty"`
	Sheets        []string   `json:"sheets,omitempty"`
	ActiveSheet   string     `json:"active_sheet,omitempty"`
	Headers       []string   `json:"headers,omitempty"`
	Rows          [][]string `json:"rows,omitempty"`
	TotalRows     int        `json:"total_rows,omitempty"`
	EstimatedRows bool       `json:"estimated_rows,omitempty"`
	TotalCols     int        `json:"total_cols,omitempty"`
	Truncated     bool       `json:"truncated,omitempty"`
	FileCount     int        `json:"file_count,omitempty"`
}

// Equal reports whether two TablePreview values carry identical metadata.
func (t TablePreview) Equal(o TablePreview) bool {
	if t.Filename != o.Filename ||
		t.Format != o.Format ||
		t.Delimiter != o.Delimiter ||
		t.ActiveSheet != o.ActiveSheet ||
		t.TotalRows != o.TotalRows ||
		t.EstimatedRows != o.EstimatedRows ||
		t.TotalCols != o.TotalCols ||
		t.Truncated != o.Truncated ||
		t.FileCount != o.FileCount ||
		!slices.Equal(t.Sheets, o.Sheets) ||
		!slices.Equal(t.Headers, o.Headers) ||
		len(t.Rows) != len(o.Rows) {
		return false
	}
	for i := range t.Rows {
		if !slices.Equal(t.Rows[i], o.Rows[i]) {
			return false
		}
	}
	return true
}

// ParseTablePreview decodes a table_preview.v1 payload and validates it.
func ParseTablePreview(payload []byte) (TablePreview, bool) {
	if len(payload) == 0 {
		return TablePreview{}, false
	}
	var tp TablePreview
	if err := json.Unmarshal(payload, &tp); err != nil {
		return TablePreview{}, false
	}
	if strings.TrimSpace(tp.Format) == "" {
		return TablePreview{}, false
	}
	return tp, true
}

// SearchTerms returns concise keywords for history search indexing.
func (t TablePreview) SearchTerms() string {
	var parts []string
	if t.Format != "" {
		parts = append(parts, t.Format, strings.ToLower(t.Format))
	}
	parts = append(parts, "table", "spreadsheet", "表格")
	for _, s := range t.Sheets {
		if s != "" {
			parts = append(parts, s)
		}
	}
	for _, h := range t.Headers {
		if h != "" {
			parts = append(parts, h)
		}
	}
	return strings.Join(parts, " ")
}

type csvPreviewProvider struct{}

func (csvPreviewProvider) AnnotationType() string          { return TableAnnotation }
func (csvPreviewProvider) RequiredTags() []string          { return nil }
func (csvPreviewProvider) Enabled(s resolvedSettings) bool { return s.csvPreview }

func (csvPreviewProvider) Enrich(ctx context.Context, item plugin.Item, source plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type != "files" {
		return providerOutput{}, false, nil
	}
	parts := source.Parts()
	var fileCount int
	firstIdx := -1
	firstFormat := ""
	for i, p := range parts {
		if !p.File {
			continue
		}
		fileCount++
		if format := csvFormatForPart(p); format != "" && firstIdx < 0 {
			firstIdx = i
			firstFormat = format
		}
	}
	if firstIdx < 0 {
		return providerOutput{}, false, nil
	}

	part := parts[firstIdx]
	r, err := source.OpenPart(ctx, firstIdx)
	if err != nil {
		return providerOutput{}, false, err
	}
	defer func() { _ = r.Close() }()

	tp, ok := inspectCSV(r, firstFormat, part.Size)
	if !ok {
		return providerOutput{}, false, nil
	}
	tp.Filename = strings.TrimSpace(part.Name)
	tp.FileCount = fileCount
	return buildTableOutput(tp)
}

type spreadsheetPreviewProvider struct{}

func (spreadsheetPreviewProvider) AnnotationType() string          { return TableAnnotation }
func (spreadsheetPreviewProvider) RequiredTags() []string          { return nil }
func (spreadsheetPreviewProvider) Enabled(s resolvedSettings) bool { return s.spreadsheetPreview }

func (spreadsheetPreviewProvider) Enrich(ctx context.Context, item plugin.Item, source plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type != "files" {
		return providerOutput{}, false, nil
	}
	parts := source.Parts()
	var fileCount int
	firstIdx := -1
	for i, p := range parts {
		if !p.File {
			continue
		}
		fileCount++
		if isXLSXPart(p) && firstIdx < 0 {
			firstIdx = i
		}
	}
	if firstIdx < 0 {
		return providerOutput{}, false, nil
	}

	part := parts[firstIdx]
	if part.Size > maxXLSXFileBytes {
		return providerOutput{}, false, nil
	}
	r, err := source.OpenPart(ctx, firstIdx)
	if err != nil {
		return providerOutput{}, false, err
	}
	defer func() { _ = r.Close() }()

	tp, ok := inspectXLSX(r, part.Size)
	if !ok {
		return providerOutput{}, false, nil
	}
	tp.Filename = strings.TrimSpace(part.Name)
	tp.FileCount = fileCount
	return buildTableOutput(tp)
}

func buildTableOutput(tp TablePreview) (providerOutput, bool, error) {
	payload, err := json.Marshal(tp)
	if err != nil {
		return providerOutput{}, false, err
	}
	out := providerOutput{
		annotation: plugin.EnrichmentAnnotation{
			Type:        TableAnnotation,
			PayloadJSON: payload,
		},
	}
	if terms := tp.SearchTerms(); terms != "" {
		out.searchDocs = []plugin.EnrichmentSearchDoc{{
			Kind: "table_meta",
			Text: terms,
		}}
	}
	return out, true, nil
}

func csvFormatForPart(p plugin.ActionPart) string {
	lower := strings.ToLower(strings.TrimSpace(p.Name))
	switch {
	case strings.HasSuffix(lower, ".tsv"):
		return "TSV"
	case strings.HasSuffix(lower, ".csv"):
		return "CSV"
	}
	switch strings.ToLower(strings.TrimSpace(p.MIME)) {
	case "text/tab-separated-values":
		return "TSV"
	case "text/csv":
		return "CSV"
	}
	return ""
}

func isXLSXPart(p plugin.ActionPart) bool {
	lower := strings.ToLower(strings.TrimSpace(p.Name))
	if strings.HasSuffix(lower, ".xlsx") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(p.MIME), "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
}

func inspectCSV(r io.Reader, format string, partSize int64) (TablePreview, bool) {
	buf, partial, ok := readBoundedCSV(r)
	if !ok {
		return TablePreview{}, false
	}

	delim := detectCSVDelimiter(buf, format)
	headers, rows, totalDataRows, totalCols := parseCSVRecords(buf, delim)
	if len(headers) == 0 {
		return TablePreview{}, false
	}

	estimated := false
	if partial && partSize > int64(len(buf)) && totalDataRows > 0 {
		avgBytes := float64(len(buf)) / float64(totalDataRows+1)
		if avgBytes > 0 {
			if est := int(float64(partSize)/avgBytes) - 1; est > totalDataRows {
				totalDataRows = est
				estimated = true
			}
		}
	}

	delimLabel := string(delim)
	if delim == '\t' {
		delimLabel = "TAB"
	}
	return TablePreview{
		Format:        format,
		Delimiter:     delimLabel,
		Headers:       headers,
		Rows:          rows,
		TotalRows:     totalDataRows,
		EstimatedRows: estimated,
		TotalCols:     totalCols,
		Truncated:     partial || totalDataRows > len(rows) || totalCols > maxTableCols,
	}, true
}

func readBoundedCSV(r io.Reader) ([]byte, bool, bool) {
	buf, err := io.ReadAll(io.LimitReader(r, maxCSVPreviewBytes+1))
	if err != nil || len(buf) == 0 {
		return nil, false, false
	}
	partial := int64(len(buf)) > maxCSVPreviewBytes
	if partial {
		buf = buf[:maxCSVPreviewBytes]
		if idx := bytes.LastIndexByte(buf, '\n'); idx > 0 {
			buf = buf[:idx+1]
		}
	}
	buf = bytes.TrimPrefix(buf, []byte{0xEF, 0xBB, 0xBF})
	if bytes.IndexByte(buf, 0) >= 0 {
		return nil, false, false
	}
	return buf, partial, true
}

func parseCSVRecords(buf []byte, delim rune) (headers []string, rows [][]string, totalDataRows, totalCols int) {
	cr := csv.NewReader(bytes.NewReader(buf))
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true

	for {
		rec, rerr := cr.Read()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			if len(headers) == 0 {
				return nil, nil, 0, 0
			}
			break
		}
		if len(rec) == 0 {
			continue
		}
		totalCols = max(totalCols, len(rec))
		if len(headers) == 0 {
			headers = trimTableRow(rec, maxTableCols)
			continue
		}
		totalDataRows++
		if len(rows) < maxTableRows {
			rows = append(rows, trimTableRow(rec, maxTableCols))
		}
	}
	return headers, rows, totalDataRows, totalCols
}

func detectCSVDelimiter(buf []byte, format string) rune {
	if format == "TSV" {
		return '\t'
	}
	firstLine, _, _ := bytes.Cut(buf, []byte{'\n'})
	commas := bytes.Count(firstLine, []byte{','})
	tabs := bytes.Count(firstLine, []byte{'\t'})
	semis := bytes.Count(firstLine, []byte{';'})
	if tabs > commas && tabs >= semis {
		return '\t'
	}
	if semis > commas && semis > tabs {
		return ';'
	}
	return ','
}

func trimTableRow(rec []string, maxCols int) []string {
	limit := min(len(rec), maxCols)
	out := make([]string, limit)
	for i := range limit {
		out[i] = truncateRunes(strings.TrimSpace(rec[i]), maxTableCellRunes)
	}
	return out
}

func inspectXLSX(r io.Reader, size int64) (TablePreview, bool) {
	zr, ok := openZipReader(r, size, maxStreamArchiveBytes)
	if !ok {
		return TablePreview{}, false
	}
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[f.Name] = f
	}

	sheets, firstRelID := parseXLSXWorkbookSheets(files["xl/workbook.xml"])
	sheetFile := findFirstXLSXSheet(files, firstRelID)
	if len(sheets) == 0 && sheetFile == nil {
		return TablePreview{}, false
	}

	tp := TablePreview{
		Format: "XLSX",
		Sheets: sheets,
	}
	if len(sheets) > 0 {
		tp.ActiveSheet = sheets[0]
	}
	if sheetFile == nil {
		return tp, true
	}

	rawRows, neededStrings, totalCols, hasMoreRows := parseXLSXSheetHead(sheetFile)
	if len(neededStrings) > 0 {
		ss := files["xl/sharedStrings.xml"]
		if ss == nil || ss.UncompressedSize64 > maxXLSXSharedStringsBytes {
			// Degrade cleanly to sheet-list overview instead of rendering a half-blank grid.
			tp.Truncated = true
			return tp, len(tp.Sheets) > 0
		}
		resolved := resolveXLSXSharedStrings(ss, neededStrings)
		applyXLSXSharedStrings(rawRows, resolved)
	}

	if len(rawRows) > 0 {
		tp.Headers = materializeXLSXRow(rawRows[0], min(totalCols, maxTableCols))
		for i := 1; i < len(rawRows); i++ {
			tp.Rows = append(tp.Rows, materializeXLSXRow(rawRows[i], min(totalCols, maxTableCols)))
		}
		tp.TotalCols = totalCols
		tp.TotalRows = len(tp.Rows)
		tp.Truncated = hasMoreRows || totalCols > maxTableCols
		if hasMoreRows {
			tp.EstimatedRows = true
		}
	}
	return tp, true
}

func applyXLSXSharedStrings(rawRows [][]xlsxCell, resolved map[int]string) {
	for i := range rawRows {
		for j := range rawRows[i] {
			if rawRows[i][j].sharedIdx >= 0 {
				rawRows[i][j].value = truncateRunes(strings.TrimSpace(resolved[rawRows[i][j].sharedIdx]), maxTableCellRunes)
			}
		}
	}
}

func parseXLSXWorkbookSheets(f *zip.File) (sheets []string, firstRelID string) {
	if f == nil || f.UncompressedSize64 > maxXLSXWorkbookXMLBytes {
		return nil, ""
	}
	rc, err := f.Open()
	if err != nil {
		return nil, ""
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(io.LimitReader(rc, maxXLSXWorkbookXMLBytes))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			continue
		}
		name, relID := extractXLSXSheetAttrs(se.Attr)
		if name != "" {
			if len(sheets) == 0 && relID != "" {
				firstRelID = relID
			}
			sheets = append(sheets, name)
		}
		if len(sheets) >= maxTableSheets {
			break
		}
	}
	return sheets, firstRelID
}

func extractXLSXSheetAttrs(attrs []xml.Attr) (name, relID string) {
	for _, attr := range attrs {
		switch attr.Name.Local {
		case "name":
			name = truncateRunes(strings.TrimSpace(attr.Value), maxTableCellRunes)
		case "id":
			relID = strings.TrimSpace(attr.Value)
		}
	}
	return name, relID
}

func resolveXLSXSheetTarget(f *zip.File, relID string) string {
	if f == nil || relID == "" || f.UncompressedSize64 > maxXLSXWorkbookXMLBytes {
		return ""
	}
	rc, err := f.Open()
	if err != nil {
		return ""
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(io.LimitReader(rc, maxXLSXWorkbookXMLBytes))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		var id, target string
		for _, attr := range se.Attr {
			switch attr.Name.Local {
			case "Id":
				id = strings.TrimSpace(attr.Value)
			case "Target":
				target = strings.TrimSpace(attr.Value)
			}
		}
		if id == relID && target != "" {
			target = strings.ReplaceAll(target, "\\", "/")
			target = strings.TrimPrefix(target, "/")
			if !strings.HasPrefix(target, "xl/") {
				target = "xl/" + strings.TrimPrefix(target, "./")
			}
			return target
		}
	}
	return ""
}

func findFirstXLSXSheet(files map[string]*zip.File, firstRelID string) *zip.File {
	if target := resolveXLSXSheetTarget(files["xl/_rels/workbook.xml.rels"], firstRelID); target != "" {
		if f := files[target]; f != nil {
			return f
		}
	}
	if f := files["xl/worksheets/sheet1.xml"]; f != nil {
		return f
	}
	var names []string
	for name := range files {
		if strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) > 0 {
		return files[names[0]]
	}
	return nil
}

type xlsxCell struct {
	col       int
	value     string
	sharedIdx int // >= 0 when referencing xl/sharedStrings.xml
}

type xlsxSheetParser struct {
	rows        [][]xlsxCell
	needed      map[int]struct{}
	maxCol      int
	curRow      []xlsxCell
	inRow       bool
	inCell      bool
	cellType    string
	cellCol     int
	nextAutoCol int
	val         strings.Builder
	captureText bool
}

func (p *xlsxSheetParser) onStart(se xml.StartElement, wantRows int) (stop bool) {
	switch se.Name.Local {
	case "row":
		if len(p.rows) >= wantRows {
			return true
		}
		p.inRow = true
		p.curRow = nil
		p.nextAutoCol = 0
	case "c":
		if !p.inRow {
			return false
		}
		p.beginCell(se.Attr)
	case "v", "t":
		if p.inCell {
			p.captureText = true
		}
	}
	return false
}

func (p *xlsxSheetParser) beginCell(attrs []xml.Attr) {
	p.inCell = true
	p.cellType = ""
	p.cellCol = p.nextAutoCol
	p.val.Reset()
	for _, attr := range attrs {
		switch attr.Name.Local {
		case "t":
			p.cellType = attr.Value
		case "r":
			if c := parseXLSXColIndex(attr.Value); c >= 0 {
				p.cellCol = c
			}
		}
	}
	p.nextAutoCol = p.cellCol + 1
}

func (p *xlsxSheetParser) finishCell() {
	p.inCell = false
	p.maxCol = max(p.maxCol, p.cellCol+1)
	if p.cellCol < 0 || p.cellCol >= maxTableCols {
		return
	}
	raw := strings.TrimSpace(p.val.String())
	cell := xlsxCell{col: p.cellCol, sharedIdx: -1}
	switch p.cellType {
	case "s":
		if idx, err := strconv.Atoi(raw); err == nil && idx >= 0 {
			cell.sharedIdx = idx
			p.needed[idx] = struct{}{}
		}
	case "b":
		if raw == "1" {
			cell.value = "TRUE"
		} else {
			cell.value = "FALSE"
		}
	default:
		cell.value = truncateRunes(raw, maxTableCellRunes)
	}
	p.curRow = append(p.curRow, cell)
}

func (p *xlsxSheetParser) onEnd(ee xml.EndElement) {
	switch ee.Name.Local {
	case "v", "t":
		p.captureText = false
	case "c":
		if p.inCell {
			p.finishCell()
		}
	case "row":
		if p.inRow {
			if len(p.curRow) > 0 {
				p.rows = append(p.rows, p.curRow)
			}
			p.inRow = false
		}
	}
}

func parseXLSXSheetHead(f *zip.File) (rows [][]xlsxCell, needed map[int]struct{}, maxCol int, hasMore bool) {
	rc, err := f.Open()
	if err != nil {
		return nil, nil, 0, false
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(io.LimitReader(rc, maxXLSXSheetXMLBytes))
	p := &xlsxSheetParser{needed: make(map[int]struct{})}
	const wantRows = maxTableRows + 1

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if p.onStart(t, wantRows) {
				return p.rows, p.needed, p.maxCol, true
			}
		case xml.CharData:
			if p.captureText {
				p.val.Write(t)
			}
		case xml.EndElement:
			p.onEnd(t)
		}
	}
	return p.rows, p.needed, p.maxCol, false
}

func parseXLSXColIndex(ref string) int {
	col := 0
	seen := false
	for i := 0; i < len(ref); i++ {
		ch := ref[i]
		if ch >= 'A' && ch <= 'Z' {
			col = col*26 + int(ch-'A'+1)
			seen = true
		} else if ch >= 'a' && ch <= 'z' {
			col = col*26 + int(ch-'a'+1)
			seen = true
		} else {
			break
		}
	}
	if !seen {
		return -1
	}
	return col - 1
}

func resolveXLSXSharedStrings(f *zip.File, needed map[int]struct{}) map[int]string {
	out := make(map[int]string, len(needed))
	rc, err := f.Open()
	if err != nil {
		return out
	}
	defer func() { _ = rc.Close() }()

	maxNeeded := maxNeededKey(needed)
	dec := xml.NewDecoder(io.LimitReader(rc, maxXLSXSharedStringsBytes))
	siIdx := -1
	inSI, inT := false, false
	var buf strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "si" {
				siIdx++
				if siIdx > maxNeeded {
					return out
				}
				_, inSI = needed[siIdx]
				buf.Reset()
			} else if t.Name.Local == "t" && inSI {
				inT = true
			}
		case xml.CharData:
			if inT {
				buf.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inT = false
			} else if t.Name.Local == "si" && inSI {
				out[siIdx] = buf.String()
				inSI = false
				if len(out) == len(needed) {
					return out
				}
			}
		}
	}
	return out
}

func maxNeededKey(needed map[int]struct{}) int {
	m := -1
	for idx := range needed {
		m = max(m, idx)
	}
	return m
}

func materializeXLSXRow(cells []xlsxCell, cols int) []string {
	if cols <= 0 {
		return nil
	}
	out := make([]string, cols)
	for _, c := range cells {
		if c.col >= 0 && c.col < cols {
			out[c.col] = c.value
		}
	}
	return out
}
