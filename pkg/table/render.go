package table

import (
	"fmt"
	"io"
	"strings"
)

func (t *Table) CalculateWidths() []int {
	numCols := len(t.columns)
	if numCols == 0 {
		return nil
	}

	naturalWidths := make([]int, numCols)
	for i, col := range t.columns {
		w := StringWidth(col.Title)
		if col.MinWidth > w {
			w = col.MinWidth
		}
		naturalWidths[i] = w
	}

	for _, row := range t.rows {
		for i := 0; i < numCols && i < len(row.Cells); i++ {
			w := StringWidth(row.Cells[i].Text)
			if w > naturalWidths[i] {
				naturalWidths[i] = w
			}
		}
	}

	for i, col := range t.columns {
		if col.MaxWidth > 0 && naturalWidths[i] > col.MaxWidth {
			naturalWidths[i] = col.MaxWidth
		}
	}

	termW := t.termWidth
	if termW <= 0 {
		termW = DetectTerminalWidth()
	}

	indentW := StringWidth(t.indent)
	totalPad := (numCols - 1) * t.padding
	available := termW - indentW - totalPad
	if available < numCols*4 {
		available = numCols * 4
	}

	totalNatural := 0
	for _, w := range naturalWidths {
		totalNatural += w
	}

	if totalNatural <= available {
		return naturalWidths
	}

	// Truncation pass: distribute reduction across flexible columns
	widths := make([]int, numCols)
	copy(widths, naturalWidths)
	excess := totalNatural - available

	var flexibleIndices []int
	for i, col := range t.columns {
		if col.Flexible {
			flexibleIndices = append(flexibleIndices, i)
		}
	}

	if len(flexibleIndices) == 0 {
		// If no flexible columns declared, treat all columns as flexible
		for i := range t.columns {
			flexibleIndices = append(flexibleIndices, i)
		}
	}

	// Shrink flexible columns down towards MinWidth
	for excess > 0 {
		shrunkAny := false
		for _, idx := range flexibleIndices {
			minW := t.columns[idx].MinWidth
			if minW < 4 {
				minW = 4
			}
			if widths[idx] > minW && excess > 0 {
				widths[idx]--
				excess--
				shrunkAny = true
			}
		}
		if !shrunkAny {
			break
		}
	}

	// If still excess, shrink flexible columns further down to 3
	for excess > 0 {
		shrunkAny := false
		for _, idx := range flexibleIndices {
			if widths[idx] > 3 && excess > 0 {
				widths[idx]--
				excess--
				shrunkAny = true
			}
		}
		if !shrunkAny {
			break
		}
	}

	return widths
}

func (t *Table) Render(w io.Writer) error {
	numCols := len(t.columns)
	if numCols == 0 {
		return nil
	}

	widths := t.CalculateWidths()
	padStr := strings.Repeat(" ", t.padding)

	// Render Header
	var headerParts []string
	for i, col := range t.columns {
		title := col.Title
		cellW := widths[i]
		if StringWidth(title) > cellW {
			title = TruncateString(title, cellW)
		}
		renderedTitle := col.HeaderStyle.Render(title)
		padded := padCell(title, renderedTitle, cellW, col.Align)
		headerParts = append(headerParts, padded)
	}
	if _, err := fmt.Fprintf(w, "%s%s\n", t.indent, strings.Join(headerParts, padStr)); err != nil {
		return err
	}

	// Render Divider Line
	if t.showDivider {
		totalW := 0
		for _, w := range widths {
			totalW += w
		}
		totalW += (numCols - 1) * t.padding
		divider := t.dividerStyle.Render(strings.Repeat("─", totalW))
		if _, err := fmt.Fprintf(w, "%s%s\n", t.indent, divider); err != nil {
			return err
		}
	}

	// Calculate row slicing for pagination
	rowsToRender := t.rows
	totalRows := len(t.rows)
	isPaginated := t.limit > 0

	var startIdx, endIdx, totalPages int
	if isPaginated {
		page := t.page
		if page < 1 {
			page = 1
		}
		if totalRows > 0 {
			totalPages = (totalRows + t.limit - 1) / t.limit
		} else {
			totalPages = 1
		}

		startIdx = (page - 1) * t.limit
		if startIdx < totalRows {
			endIdx = startIdx + t.limit
			if endIdx > totalRows {
				endIdx = totalRows
			}
			rowsToRender = t.rows[startIdx:endIdx]
		} else {
			rowsToRender = nil
			startIdx = totalRows
			endIdx = totalRows
		}
	}

	// Render Rows
	for _, row := range rowsToRender {
		var rowParts []string
		for i, col := range t.columns {
			cellText := ""
			cellStyled := ""
			if i < len(row.Cells) {
				cellText = row.Cells[i].Text
				cellStyled = row.Cells[i].Styled
				if cellStyled == "" {
					if row.Cells[i].Style != nil {
						cellStyled = row.Cells[i].Style.Render(cellText)
					} else {
						cellStyled = col.CellStyle.Render(cellText)
					}
				}
			}

			cellW := widths[i]
			if StringWidth(cellText) > cellW {
				if col.Flexible && !col.EndTruncate && strings.Contains(cellText, "/") {
					cellText = TruncatePath(cellText, cellW)
				} else {
					cellText = TruncateString(cellText, cellW)
				}
				if i < len(row.Cells) && row.Cells[i].Style != nil {
					cellStyled = row.Cells[i].Style.Render(cellText)
				} else {
					cellStyled = col.CellStyle.Render(cellText)
				}
			}

			padded := padCell(cellText, cellStyled, cellW, col.Align)
			rowParts = append(rowParts, padded)
		}
		if _, err := fmt.Fprintf(w, "%s%s\n", t.indent, strings.Join(rowParts, padStr)); err != nil {
			return err
		}

		if row.Detail != "" {
			if _, err := fmt.Fprintf(w, "%s%s%s\n", t.indent, t.detailOffset(widths), t.detailStyle.Render(row.Detail)); err != nil {
				return err
			}
		}
	}

	// Render Pagination Footer
	if isPaginated {
		var paginationInfo string
		if totalRows == 0 {
			paginationInfo = "Showing 0 of 0 rows"
		} else if len(rowsToRender) == 0 {
			paginationInfo = fmt.Sprintf("Page %d of %d (no rows on this page, total: %d)", t.page, totalPages, totalRows)
		} else {
			paginationInfo = fmt.Sprintf("Showing %d-%d of %d rows (Page %d/%d)", startIdx+1, endIdx, totalRows, t.page, totalPages)
		}
		footerText := t.dividerStyle.Render(paginationInfo)
		if _, err := fmt.Fprintf(w, "\n%s%s\n", t.indent, footerText); err != nil {
			return err
		}
	}

	return nil
}

func (t *Table) String() string {
	var buf strings.Builder
	_ = t.Render(&buf)
	return buf.String()
}

// detailOffset returns the spaces that align a detail line with the table's
// detail column.
func (t *Table) detailOffset(widths []int) string {
	offset := 0
	for i := 0; i < t.detailColumn && i < len(widths); i++ {
		offset += widths[i] + t.padding
	}
	if offset <= 0 {
		return ""
	}
	return strings.Repeat(" ", offset)
}

func padCell(plain string, styled string, targetWidth int, align Alignment) string {
	visualWidth := StringWidth(plain)
	if visualWidth >= targetWidth {
		return styled
	}

	diff := targetWidth - visualWidth
	switch align {
	case AlignRight:
		return strings.Repeat(" ", diff) + styled
	case AlignCenter:
		left := diff / 2
		right := diff - left
		return strings.Repeat(" ", left) + styled + strings.Repeat(" ", right)
	default: // AlignLeft
		return styled + strings.Repeat(" ", diff)
	}
}
