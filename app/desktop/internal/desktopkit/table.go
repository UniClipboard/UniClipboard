package desktopkit

import (
	"maps"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type TableColumn struct {
	ID    string
	Label string
	// Align 为 ui.Start / ui.Center / ui.End；零值按 Start。
	Align s.Alignment
	// Fill 占满剩余宽度。
	Fill bool
	// Width 是固定宽度（Fill 为 false 时；0 用默认 140）。
	Width float32
}

type TableRow struct {
	ID    string
	Cells map[string]func()
}

type TableProps struct {
	OnEvent func()
	Label   string
	Columns []TableColumn
	// FixedColumns disables column resizing and reordering for this table.
	FixedColumns bool
	Rows         []TableRow
	Menu         func(ids []string) []MenuEntry
	// Empty 在没有行时代替表格显示。
	Empty string
}

func (k Kit) Table(st *ListState, p TableProps) ui.Element {
	lk := k.listLook()
	if len(p.Rows) == 0 {
		st.begin()
		st.bind(nil)
		st.sel.Clear()
		return ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Label(p.Label).Children(func() {
			k.Text(p.Empty, TextProps{Tone: ToneSecondary})
		})
	}
	ids := make([]string, len(p.Rows))
	for i, r := range p.Rows {
		ids[i] = r.ID
	}
	st.begin()
	st.bind(ids)
	st.gridLayout = false
	if st.tableLayout == nil {
		st.tableLayout = ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal)
	}
	layout := st.tableLayout.Peek()
	cols := make([]ui.TableColumn, len(p.Columns))
	for i, col := range p.Columns {
		w := col.Width
		if col.Fill {
			w = 0
		} else if w == 0 {
			w = 140
		}
		cols[i] = ui.TableColumn{Title: col.Label, ID: col.ID, Width: w, Align: col.Align, Fixed: p.FixedColumns}
	}
	// mygo persists a resized filling column as a fixed width. Keep a trailing
	// flexible column when that removes the final source of width allocation.
	hasFill, hasFlex := false, false
	for i, col := range p.Columns {
		hasFill = hasFill || col.Fill
		w := cols[i].Width
		if saved, ok := layout.Widths[col.ID]; ok {
			w = saved
		}
		hasFlex = hasFlex || w <= 0
	}
	order := slices.DeleteFunc(slices.Clone(layout.Order), func(id string) bool {
		return !slices.ContainsFunc(cols, func(col ui.TableColumn) bool { return col.ID == id })
	})
	for _, col := range cols {
		if !slices.Contains(order, col.ID) {
			order = append(order, col.ID)
		}
	}
	if hasFill && !hasFlex {
		last := order[len(order)-1]
		for i := range cols {
			if cols[i].ID == last {
				cols[i].MinWidth = max(cols[i].Width, 16)
				cols[i].Width = 0
				break
			}
		}
		layout.Widths = maps.Clone(layout.Widths)
		delete(layout.Widths, last)
	}

	constrainTableColumnWidths(&hasFill, st, cols, &order, &layout)

	if st.tableColumnWidths == nil {
		st.tableColumnWidths = make(map[string]float32)
	}

	table := ui.Table(p.Rows, func(row TableRow) string { return row.ID }, cols, func(row TableRow, ci int) {
		cell := row.Cells[p.Columns[ci].ID]
		if cell == nil {
			return
		}
		box := ui.Row().Style(s.Align(s.Center), s.MinHeight(lk.rowH*0.6), s.Padding(0, lk.padX/2))

		// Extend through the native cell padding; the cell clips the stripe.

		box.Children(func() { cell() })
	})
	table.Columns(st.tableLayout).Select(st.cursor).SelectMany(st.sel).
		OnActivate(func(row TableRow) {
			st.begin()
			st.activated, st.activatedB = row.ID, true
			st.notify()
		})
	st.tableLayout.Set(layout)
	table.Rows.SelectionColor(k.selectionFill()).SelectionTextColor(k.Color("text-primary"))
	table.HeaderCell(func(cell ui.Element, i int) {
		size := cell.Size()
		ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
			st.tableColumnWidths[cols[i].ID] = w
		})
	})
	e := k.scrollingIndicatorWithState(table.Element, st.scroll).Label(p.Label)
	size := e.Size()
	ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) { st.tableWidth = w })
	st.observeList(e, table.Rows.ScrollTo, table.Rows.ScrollBy, table.Rows.Visible, p.OnEvent, func() {
		st.visible(len(ids), [2]int{}, nil)
	})
	e.OnChange(func() {
		st.begin()
		st.selectionChanged()
		st.notify()
	})
	st.bindDelete(e)
	k.listContextMenu(e, st, p.Menu, func() string { return st.hoverID })
	return e
}

func constrainTableColumnWidths(hasFill *bool, st *ListState, cols []ui.TableColumn, order *[]string, layout *ui.TableLayout) {
	if (*hasFill) && st.tableWidth > 0 {
		for i := range cols {
			var reserved float32
			before := true
			for _, id := range *order {
				if id == cols[i].ID {
					before = false
					continue
				}
				j := slices.IndexFunc(cols, func(col ui.TableColumn) bool { return col.ID == id })
				w := cols[j].Width
				if saved, ok := layout.Widths[id]; ok {
					w = saved
				}
				if w <= 0 {
					w = max(cols[j].MinWidth, 16)
					// mygo freezes flexible columns before the dragged divider.
					if before {
						w = max(w, st.tableColumnWidths[id])
					}
				}
				reserved += max(w, cols[j].MinWidth, 16)
			}
			cols[i].MaxWidth = max(cols[i].MinWidth, 16, st.tableWidth-reserved)
		}
	}
}
