// Package clitable renders the subset of cli-table3@0.6.0's layout used by the
// TS CLI's read commands. Colors are not applied: the parity capture
// environment is non-TTY with NO_COLOR=1, and chalk/style colors are absent
// from every fixture. Borders, padding, alignment, colSpan and auto widths are
// byte-compatible with cli-table3.
package clitable

import (
	"regexp"
	"strings"
)

// Align is a cell's horizontal alignment.
type Align int

const (
	AlignLeft Align = iota
	AlignCenter
	AlignRight
)

// VAlign is a cell's vertical alignment.
type VAlign int

const (
	VAlignTop VAlign = iota
	VAlignCenter
	VAlignBottom
)

// Cell is one table cell. ColSpan defaults to 1.
type Cell struct {
	Content string
	ColSpan int
	HAlign  Align
	// SetHAlign distinguishes an explicit left from "inherit column align".
	SetHAlign bool
	VAlign    VAlign
	SetVAlign bool
}

// Table mirrors the cli-table3 options used by the CLI.
type Table struct {
	// ColWidths are fixed widths including cell padding. nil or 0 entries are
	// auto-sized, matching cli-table3's [] semantics.
	ColWidths []int
	ColAligns []Align
	// WordWrap wraps cell content to the fixed column width (cli-table3's
	// `wordWrap: true`). Only fixed-width columns are wrapped.
	WordWrap bool
	Head     []Cell
	Rows     [][]Cell
}

type drawCell struct {
	content    string
	colSpan    int
	x          int
	y          int
	hAlign     Align
	hasAlign   bool
	vAlign     VAlign
	hasVAlign  bool
	widths     []int
	width      int
	lines      []string
	lastColumn int
}

type colSpanCell struct{}

type row []any

// String renders the table exactly as cli-table3's Table#toString.
func (t *Table) String() string {
	rows := t.layout()
	if len(rows) == 0 {
		return ""
	}
	widths := t.computeWidths(rows)
	for _, r := range rows {
		for _, c := range r {
			cell, ok := c.(*drawCell)
			if !ok {
				continue
			}
			cell.widths = widths[cell.x : cell.x+cell.colSpan]
			cell.width = -1
			for _, w := range cell.widths {
				cell.width += w + 1
			}
			cell.lastColumn = len(widths)
			content := cell.content
			if t.WordWrap && cell.x < len(t.ColWidths) && t.ColWidths[cell.x] > 0 {
				// cli-table3: fixedWidth = colWidths[x] - padding, plus the
				// raw widths of spanned columns.
				wrapWidth := t.ColWidths[cell.x] - 2
				for k := 1; k < cell.colSpan && cell.x+k < len(t.ColWidths); k++ {
					wrapWidth += t.ColWidths[cell.x+k]
				}
				content = strings.Join(wordWrap(wrapWidth, content), "\n")
			}
			cell.lines = strings.Split(content, "\n")
			if !cell.hasAlign && cell.x < len(t.ColAligns) {
				cell.hAlign = t.ColAligns[cell.x]
			}
		}
	}

	var out []string
	for rowIndex, r := range rows {
		out = append(out, drawTop(r, rows, rowIndex, len(widths)))
		height := 1
		for _, c := range r {
			if cell, ok := c.(*drawCell); ok && len(cell.lines) > height {
				height = len(cell.lines)
			}
		}
		for line := 0; line < height; line++ {
			var b strings.Builder
			for _, c := range r {
				cell, ok := c.(*drawCell)
				if !ok {
					continue
				}
				// cli-table3 vertical alignment: pad top/bottom so short
				// cells center or sit at the bottom of a multi-line row.
				padLen := height - len(cell.lines)
				if padLen < 0 {
					padLen = 0
				}
				padTop := 0
				switch cell.vAlign {
				case VAlignCenter:
					padTop = (padLen + 1) / 2
				case VAlignBottom:
					padTop = padLen
				}
				if line < padTop || line >= padTop+len(cell.lines) {
					b.WriteString(cell.drawLine(-1, false))
					continue
				}
				forceTruncate := len(cell.lines) > height && line+1 >= height
				b.WriteString(cell.drawLine(line-padTop, forceTruncate))
			}
			out = append(out, b.String())
		}
		if rowIndex == len(rows)-1 {
			out = append(out, drawBottom(r))
		}
	}
	return strings.Join(out, "\n")
}

func (t *Table) layout() []row {
	var rows []row
	if len(t.Head) > 0 {
		rows = append(rows, makeRow(t.Head))
	}
	for _, cells := range t.Rows {
		rows = append(rows, makeRow(cells))
	}
	if len(rows) == 0 {
		return rows
	}

	// layoutTable: assign x, shifting right past earlier cells' spans.
	for y, r := range rows {
		for columnIndex, anyCell := range r {
			cell, ok := anyCell.(*drawCell)
			if !ok {
				continue
			}
			cell.x = columnIndex
			cell.y = y
			for prevY := y; prevY >= 0; prevY-- {
				limit := columnIndex
				if prevY != y {
					limit = len(rows[prevY])
				}
				for x := 0; x < limit; x++ {
					other, ok := rows[prevY][x].(*drawCell)
					if !ok {
						continue
					}
					for conflicts(cell, other) {
						cell.x++
					}
				}
			}
		}
	}

	// fillInTable: compute max width and fill blank slots.
	maxWidth := 0
	for _, r := range rows {
		for _, c := range r {
			if cell, ok := c.(*drawCell); ok {
				if end := cell.x + cell.colSpan; end > maxWidth {
					maxWidth = end
				}
			}
		}
	}
	occupied := func(y, x int) bool {
		for _, r := range rows {
			for _, c := range r {
				cell, ok := c.(*drawCell)
				if !ok || cell.y != y {
					continue
				}
				if x >= cell.x && x < cell.x+cell.colSpan {
					return true
				}
			}
		}
		return false
	}
	for y := 0; y < len(rows); y++ {
		for x := 0; x < maxWidth; x++ {
			if occupied(y, x) {
				continue
			}
			span := 1
			for x+span < maxWidth && !occupied(y, x+span) {
				span++
			}
			cell := &drawCell{colSpan: span, x: x, y: y}
			rows[y] = insert(rows[y], cell)
			x += span - 1
		}
	}

	// addColSpanCells: one placeholder for every spanned column.
	for rowIndex := range rows {
		var next row
		for _, anyCell := range rows[rowIndex] {
			next = append(next, anyCell)
			if cell, ok := anyCell.(*drawCell); ok {
				for k := 1; k < cell.colSpan; k++ {
					next = append(next, colSpanCell{})
				}
			}
		}
		rows[rowIndex] = next
	}
	return rows
}

func makeRow(cells []Cell) row {
	r := make(row, 0, len(cells))
	for _, c := range cells {
		if c.ColSpan < 1 {
			c.ColSpan = 1
		}
		r = append(r, &drawCell{
			content: c.Content, colSpan: c.ColSpan,
			hAlign: c.HAlign, hasAlign: c.SetHAlign,
			vAlign: c.VAlign, hasVAlign: c.SetVAlign,
		})
	}
	return r
}

func conflicts(a, b *drawCell) bool {
	return a.y == b.y && a.x < b.x+b.colSpan && b.x < a.x+a.colSpan
}

func insert(r row, cell *drawCell) row {
	x := 0
	for x < len(r) {
		other, ok := r[x].(*drawCell)
		if !ok || other.x >= cell.x {
			break
		}
		x++
	}
	r = append(r, nil)
	copy(r[x+1:], r[x:])
	r[x] = cell
	return r
}

func (t *Table) computeWidths(rows []row) []int {
	widths := []int{}
	for _, r := range rows {
		for _, c := range r {
			cell, ok := c.(*drawCell)
			if !ok || cell.colSpan > 1 {
				continue
			}
			desired := displayWidth(cell.content) + 2
			if desired < 1 {
				desired = 1
			}
			for len(widths) <= cell.x {
				widths = append(widths, 0)
			}
			if desired > widths[cell.x] {
				widths[cell.x] = desired
			}
		}
	}
	for i, w := range t.ColWidths {
		for len(widths) <= i {
			widths = append(widths, 0)
		}
		if w > 0 {
			widths[i] = w
		}
	}
	var spanners []*drawCell
	for _, r := range rows {
		for _, c := range r {
			if cell, ok := c.(*drawCell); ok && cell.colSpan > 1 {
				spanners = append(spanners, cell)
			}
		}
	}
	for i := len(spanners) - 1; i >= 0; i-- {
		cell := spanners[i]
		for len(widths) < cell.x+cell.colSpan {
			widths = append(widths, 0)
		}
		existing := widths[cell.x]
		editable := 0
		if !fixedWidth(t.ColWidths, cell.x) {
			editable++
		}
		for k := 1; k < cell.colSpan; k++ {
			existing += 1 + widths[cell.x+k]
			if !fixedWidth(t.ColWidths, cell.x+k) {
				editable++
			}
		}
		desired := displayWidth(cell.content) + 2
		if desired > existing {
			i := 0
			for editable > 0 && desired > existing {
				col := cell.x + i
				if !fixedWidth(t.ColWidths, col) {
					diff := (desired - existing + editable/2) / editable // Math.round
					existing += diff
					widths[col] += diff
					editable--
				}
				i++
			}
		}
	}
	for i, w := range widths {
		if w < 1 {
			widths[i] = 1
		}
	}
	return widths
}

func fixedWidth(widths []int, i int) bool {
	return i < len(widths) && widths[i] > 0
}

func drawTop(r row, rows []row, y, totalCols int) string {
	var b strings.Builder
	for _, anyCell := range r {
		cell, ok := anyCell.(*drawCell)
		if !ok {
			continue
		}
		for offset, width := range cell.widths {
			b.WriteString(topLeftChar(rows, cell.x+offset, offset, y))
			b.WriteString(strings.Repeat("─", width))
		}
		if cell.x+cell.colSpan == totalCols {
			if y == 0 {
				b.WriteString("┐")
			} else {
				b.WriteString("┤")
			}
		}
	}
	return b.String()
}

func topLeftChar(rows []row, x, offset, y int) string {
	if y == 0 {
		if x == 0 {
			return "┌"
		}
		if offset == 0 {
			return "┬"
		}
		return "─"
	}
	if x == 0 {
		return "├"
	}
	spanAbove := false
	if y-1 < len(rows) && x < len(rows[y-1]) {
		_, spanAbove = rows[y-1][x].(colSpanCell)
	}
	if offset == 0 {
		if spanAbove {
			return "┬"
		}
		return "┼"
	}
	if spanAbove {
		return "─"
	}
	return "┴"
}

func drawBottom(r row) string {
	total := totalColumns(r)
	var b strings.Builder
	for _, anyCell := range r {
		cell, ok := anyCell.(*drawCell)
		if !ok {
			continue
		}
		if cell.x == 0 {
			b.WriteString("└")
		} else {
			b.WriteString("┴")
		}
		b.WriteString(strings.Repeat("─", cell.width))
		if cell.x+cell.colSpan == total {
			b.WriteString("┘")
		}
	}
	return b.String()
}

func totalColumns(r row) int {
	total := 0
	for _, anyCell := range r {
		if cell, ok := anyCell.(*drawCell); ok {
			if end := cell.x + cell.colSpan; end > total {
				total = end
			}
		}
	}
	return total
}

func (c *drawCell) drawLine(line int, forceTruncate bool) string {
	left := "│"
	right := ""
	if c.x+c.colSpan == c.lastColumn {
		right = "│"
	}
	inner := c.width - 2
	var content string
	if line >= 0 && line < len(c.lines) {
		content = c.lines[line]
		if forceTruncate {
			content += "…"
		}
	}
	content = pad(content, inner, c.hAlign)
	return left + " " + content + " " + right
}

func pad(s string, width int, align Align) string {
	length := displayWidth(s)
	if length >= width {
		return truncate(s, width)
	}
	gap := width - length
	switch align {
	case AlignRight:
		return strings.Repeat(" ", gap) + s
	case AlignCenter:
		right := (gap + 1) / 2
		left := gap - right
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
	default:
		return s + strings.Repeat(" ", gap)
	}
}

func truncate(s string, width int) string {
	if displayWidth(s) <= width {
		return s
	}
	if width <= 1 {
		return "…"
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := runeWidth(r)
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

func displayWidth(s string) int {
	max := 0
	for _, line := range strings.Split(s, "\n") {
		w := 0
		for _, r := range line {
			w += runeWidth(r)
		}
		if w > max {
			max = w
		}
	}
	return max
}

var whitespaceRe = regexp.MustCompile(`(\s+)`)

// wordWrap mirrors cli-table3's utils.wordWrap: greedy wrap on whitespace,
// keeping the original separators between words on the same line. A word
// longer than the limit stays on its own overlong line.
func wordWrap(maxLength int, input string) []string {
	lines := []string{}
	parts := splitWhitespace(input)
	var line strings.Builder
	lineLength := 0
	whitespace := ""
	for i := 0; i < len(parts); i += 2 {
		word := parts[i]
		newLength := lineLength + displayWidth(word)
		if lineLength > 0 && whitespace != "" {
			newLength += displayWidth(whitespace)
		}
		if newLength > maxLength {
			if lineLength != 0 {
				lines = append(lines, line.String())
			}
			line.Reset()
			line.WriteString(word)
			lineLength = displayWidth(word)
		} else {
			line.WriteString(whitespace)
			line.WriteString(word)
			lineLength = newLength
		}
		if i+1 < len(parts) {
			whitespace = parts[i+1]
		} else {
			whitespace = ""
		}
	}
	if lineLength != 0 {
		lines = append(lines, line.String())
	}
	return lines
}

// splitWhitespace returns alternating word and whitespace-run tokens,
// mirroring `input.split(/(\s+)/g)`.
func splitWhitespace(input string) []string {
	parts := []string{}
	last := 0
	for _, idx := range whitespaceRe.FindAllStringIndex(input, -1) {
		parts = append(parts, input[last:idx[0]], input[idx[0]:idx[1]])
		last = idx[1]
	}
	return append(parts, input[last:])
}

func runeWidth(r rune) int {
	if r == 0x200d || (r >= 0xfe00 && r <= 0xfe0f) {
		return 0
	}
	if (r >= 0x1f300 && r <= 0x1faff) || (r >= 0x1f004 && r <= 0x1f0cf) {
		return 2
	}
	if r >= 0x1100 && (r <= 0x115f || r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x20000 && r <= 0x3fffd)) {
		return 2
	}
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	return 1
}
