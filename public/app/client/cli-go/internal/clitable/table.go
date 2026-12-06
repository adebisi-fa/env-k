// Package clitable renders the subset of cli-table3@0.6.0's layout used by the
// TS CLI's read commands. Colors are not applied: the parity capture
// environment is non-TTY with NO_COLOR=1, and chalk/style colors are absent
// from every fixture. Borders, padding, alignment, colSpan, rowSpan and auto
// widths/heights are byte-compatible with cli-table3.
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

// Cell is one table cell. ColSpan/RowSpan default to 1.
type Cell struct {
	Content string
	ColSpan int
	RowSpan int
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

// drawPos requests one of cli-table3's three cell draw modes.
type drawPos struct {
	top    bool
	bottom bool
	line   int
}

// spanning is cli-table3's spanningCell argument: the row offset of a
// RowSpanCell delegation, or 0 for an ordinary content line.
type drawReq struct {
	pos      drawPos
	spanning int
}

type tableCell interface {
	draw(req drawReq) string
	x() int
	y() int
	colSpan() int
	rowSpan() int
}

type drawCell struct {
	content   string
	colSpanN  int
	rowSpanN  int
	xPos      int
	yPos      int
	hAlign    Align
	hasAlign  bool
	vAlign    VAlign
	hasVAlign bool
	widths    []int
	heights   []int
	width     int
	height    int
	lines     []string
	cells     []row
	drawRight bool
}

type colSpanCell struct {
	xPos, yPos int
}

type rowSpanCell struct {
	original   *drawCell
	xPos, yPos int
	colSpanN   int
	cellOffset int
	offset     int
}

type row []tableCell

func (c *drawCell) x() int       { return c.xPos }
func (c *drawCell) y() int       { return c.yPos }
func (c *drawCell) colSpan() int { return c.colSpanN }
func (c *drawCell) rowSpan() int { return c.rowSpanN }

func (c *colSpanCell) x() int       { return c.xPos }
func (c *colSpanCell) y() int       { return c.yPos }
func (c *colSpanCell) colSpan() int { return 1 }
func (c *colSpanCell) rowSpan() int { return 1 }
func (c *colSpanCell) draw(drawReq) string {
	return ""
}

func (c *rowSpanCell) x() int       { return c.xPos }
func (c *rowSpanCell) y() int       { return c.yPos }
func (c *rowSpanCell) colSpan() int { return c.colSpanN }
func (c *rowSpanCell) rowSpan() int { return 1 }

// draw delegates to the original cell with cli-table3's RowSpanCell offsets:
// the "top" border of the lower row draws a content line, and content lines
// continue where the previous drawn line left off.
func (c *rowSpanCell) draw(req drawReq) string {
	switch {
	case req.pos.top:
		return c.original.draw(drawReq{pos: drawPos{line: c.offset}, spanning: c.cellOffset})
	case req.pos.bottom:
		return c.original.draw(drawReq{pos: drawPos{bottom: true}})
	default:
		return c.original.draw(drawReq{pos: drawPos{line: c.offset + 1 + req.pos.line}})
	}
}

// String renders the table exactly as cli-table3's Table#toString.
func (t *Table) String() string {
	rows := t.layout()
	if len(rows) == 0 {
		return ""
	}
	for _, r := range rows {
		for _, c := range r {
			if cell, ok := c.(*drawCell); ok {
				cell.mergeOptions(t)
			}
		}
	}
	widths := t.computeWidths(rows)
	heights := t.computeHeights(rows)
	for _, r := range rows {
		for _, c := range r {
			switch cell := c.(type) {
			case *drawCell:
				if !cell.hasAlign && cell.xPos < len(t.ColAligns) {
					cell.hAlign = t.ColAligns[cell.xPos]
				}
				cell.widths = widths[cell.xPos : cell.xPos+cell.colSpanN]
				cell.width = -1
				for _, w := range cell.widths {
					cell.width += w + 1
				}
				cell.heights = heights[cell.yPos : cell.yPos+cell.rowSpanN]
				cell.height = -1
				for _, h := range cell.heights {
					cell.height += h + 1
				}
				cell.cells = rows
				cell.drawRight = cell.xPos+cell.colSpanN == len(widths)
			case *rowSpanCell:
				cell.cellOffset = cell.yPos - cell.original.yPos
				cell.offset = findDimension(heights, cell.original.yPos, cell.cellOffset)
			}
		}
	}

	var out []string
	for rowIndex, r := range rows {
		out = append(out, doDraw(r, drawReq{pos: drawPos{top: true}}))
		for line := 0; line < heights[rowIndex]; line++ {
			out = append(out, doDraw(r, drawReq{pos: drawPos{line: line}}))
		}
		if rowIndex == len(rows)-1 {
			out = append(out, doDraw(r, drawReq{pos: drawPos{bottom: true}}))
		}
	}
	return strings.Join(out, "\n")
}

func doDraw(r row, req drawReq) string {
	var b strings.Builder
	for _, c := range r {
		b.WriteString(c.draw(req))
	}
	return b.String()
}

func findDimension(dimensionTable []int, startingIndex, span int) int {
	ret := dimensionTable[startingIndex]
	for i := 1; i < span; i++ {
		ret += 1 + dimensionTable[startingIndex+i]
	}
	return ret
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
			cell.xPos = columnIndex
			cell.yPos = y
			for prevY := y; prevY >= 0; prevY-- {
				limit := columnIndex
				if prevY != y {
					limit = len(rows[prevY])
				}
				for x := 0; x < limit; x++ {
					other := rows[prevY][x]
					for cellsConflict(cell, other) {
						cell.xPos++
					}
				}
			}
		}
	}

	fillInTable(rows)
	addRowSpanCells(rows)
	addColSpanCells(rows)
	return rows
}

// fillInTable mirrors cli-table3's layout-manager.fillInTable: every free slot
// gets a blank cell that spans the free run (and the blank rows below it).
func fillInTable(rows []row) {
	hMax := len(rows)
	wMax := maxWidth(rows)
	for y := 0; y < hMax; y++ {
		for x := 0; x < wMax; x++ {
			if conflictExists(rows, x, y) {
				continue
			}
			opts := Cell{ColSpan: 1, RowSpan: 1}
			startX := x
			x++
			for x < wMax && !conflictExists(rows, x, y) {
				opts.ColSpan++
				x++
			}
			y2 := y + 1
			for y2 < hMax && allBlank(rows, y2, startX, startX+opts.ColSpan) {
				opts.RowSpan++
				y2++
			}
			cell := newDrawCell(opts)
			cell.xPos = startX
			cell.yPos = y
			rows[y] = insert(cell, rows[y])
		}
	}
}

func maxWidth(rows []row) int {
	max := 0
	for _, r := range rows {
		for _, c := range r {
			if end := c.x() + c.colSpan(); end > max {
				max = end
			}
		}
	}
	return max
}

func allBlank(rows []row, y, xMin, xMax int) bool {
	for x := xMin; x < xMax; x++ {
		if conflictExists(rows, x, y) {
			return false
		}
	}
	return true
}

func conflictExists(rows []row, x, y int) bool {
	probe := &drawCell{xPos: x, yPos: y, colSpanN: 1, rowSpanN: 1}
	for _, r := range rows {
		for _, c := range r {
			if cellsConflict(probe, c) {
				return true
			}
		}
	}
	return false
}

func addRowSpanCells(rows []row) {
	for rowIndex, r := range rows {
		snapshot := append(row(nil), r...)
		for _, anyCell := range snapshot {
			cell, ok := anyCell.(*drawCell)
			if !ok {
				continue
			}
			for i := 1; i < cell.rowSpanN; i++ {
				span := &rowSpanCell{
					original: cell,
					xPos:     cell.xPos,
					yPos:     cell.yPos + i,
					colSpanN: cell.colSpanN,
				}
				rows[rowIndex+i] = insert(span, rows[rowIndex+i])
			}
		}
	}
}

func addColSpanCells(rows []row) {
	for rowIndex := len(rows) - 1; rowIndex >= 0; rowIndex-- {
		for columnIndex := 0; columnIndex < len(rows[rowIndex]); columnIndex++ {
			cell := rows[rowIndex][columnIndex]
			for k := 1; k < cell.colSpan(); k++ {
				placeholder := &colSpanCell{xPos: cell.x() + k, yPos: cell.y()}
				next := make(row, 0, len(rows[rowIndex])+1)
				next = append(next, rows[rowIndex][:columnIndex+1]...)
				next = append(next, placeholder)
				next = append(next, rows[rowIndex][columnIndex+1:]...)
				rows[rowIndex] = next
			}
		}
	}
}

func makeRow(cells []Cell) row {
	r := make(row, 0, len(cells))
	for _, c := range cells {
		r = append(r, newDrawCell(c))
	}
	return r
}

func newDrawCell(c Cell) *drawCell {
	if c.ColSpan < 1 {
		c.ColSpan = 1
	}
	if c.RowSpan < 1 {
		c.RowSpan = 1
	}
	return &drawCell{
		content: c.Content, colSpanN: c.ColSpan, rowSpanN: c.RowSpan,
		hAlign: c.HAlign, hasAlign: c.SetHAlign,
		vAlign: c.VAlign, hasVAlign: c.SetVAlign,
	}
}

func cellsConflict(a, b tableCell) bool {
	yMin1 := a.y()
	yMax1 := a.y() - 1 + a.rowSpan()
	yMin2 := b.y()
	yMax2 := b.y() - 1 + b.rowSpan()
	yConflict := !(yMin1 > yMax2 || yMin2 > yMax1)

	xMin1 := a.x()
	xMax1 := a.x() - 1 + a.colSpan()
	xMin2 := b.x()
	xMax2 := b.x() - 1 + b.colSpan()
	xConflict := !(xMin1 > xMax2 || xMin2 > xMax1)

	return yConflict && xConflict
}

func insert(cell tableCell, r row) row {
	x := 0
	for x < len(r) && r[x].x() < cell.x() {
		x++
	}
	r = append(r, nil)
	copy(r[x+1:], r[x:])
	r[x] = cell
	return r
}

// mergeOptions mirrors Cell#mergeTableOptions: split content into lines,
// word-wrapping only fixed-width columns.
func (c *drawCell) mergeOptions(t *Table) {
	if t.WordWrap && c.xPos < len(t.ColWidths) && t.ColWidths[c.xPos] > 0 {
		wrapWidth := t.ColWidths[c.xPos] - 2
		for k := 1; k < c.colSpanN && c.xPos+k < len(t.ColWidths); k++ {
			wrapWidth += t.ColWidths[c.xPos+k]
		}
		c.lines = wordWrap(wrapWidth, c.content)
	} else {
		c.lines = strings.Split(c.content, "\n")
	}
}

func (t *Table) computeWidths(rows []row) []int {
	widths := []int{}
	for _, r := range rows {
		for _, c := range r {
			cell, ok := c.(*drawCell)
			if !ok || cell.colSpanN > 1 {
				continue
			}
			desired := displayWidth(cell.content) + 2
			if desired < 1 {
				desired = 1
			}
			for len(widths) <= cell.xPos {
				widths = append(widths, 0)
			}
			if desired > widths[cell.xPos] {
				widths[cell.xPos] = desired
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
			if cell, ok := c.(*drawCell); ok && cell.colSpanN > 1 {
				spanners = append(spanners, cell)
			}
		}
	}
	for i := len(spanners) - 1; i >= 0; i-- {
		cell := spanners[i]
		for len(widths) < cell.xPos+cell.colSpanN {
			widths = append(widths, 0)
		}
		existing := widths[cell.xPos]
		editable := 0
		if !fixedWidth(t.ColWidths, cell.xPos) {
			editable++
		}
		for k := 1; k < cell.colSpanN; k++ {
			existing += 1 + widths[cell.xPos+k]
			if !fixedWidth(t.ColWidths, cell.xPos+k) {
				editable++
			}
		}
		desired := displayWidth(cell.content) + 2
		if desired > existing {
			i := 0
			for editable > 0 && desired > existing {
				col := cell.xPos + i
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

// computeHeights mirrors cli-table3's computeHeights for rowSpan cells: row
// heights start as the tallest single-row cell, then each rowSpan cell grows
// the rows it covers.
func (t *Table) computeHeights(rows []row) []int {
	heights := []int{}
	var spanners []*drawCell
	for _, r := range rows {
		for _, c := range r {
			cell, ok := c.(*drawCell)
			if !ok {
				continue
			}
			if cell.rowSpanN > 1 {
				spanners = append(spanners, cell)
				continue
			}
			for len(heights) <= cell.yPos {
				heights = append(heights, 0)
			}
			if h := len(cell.lines); h > heights[cell.yPos] {
				heights[cell.yPos] = h
			}
		}
	}
	for i := len(spanners) - 1; i >= 0; i-- {
		cell := spanners[i]
		for len(heights) < cell.yPos+cell.rowSpanN {
			heights = append(heights, 0)
		}
		existing := heights[cell.yPos]
		editable := 1
		for k := 1; k < cell.rowSpanN; k++ {
			existing += 1 + heights[cell.yPos+k]
			editable++
		}
		desired := len(cell.lines)
		if desired > existing {
			i := 0
			for editable > 0 && desired > existing {
				diff := (desired - existing + editable/2) / editable // Math.round
				heights[cell.yPos+i] += diff
				existing += diff
				editable--
				i++
			}
		}
	}
	for i, h := range heights {
		if h < 1 {
			heights[i] = 1
		}
	}
	return heights
}

func fixedWidth(widths []int, i int) bool {
	return i < len(widths) && widths[i] > 0
}

func (c *drawCell) draw(req drawReq) string {
	switch {
	case req.pos.top:
		return c.drawTop()
	case req.pos.bottom:
		return c.drawBottom()
	}
	padLen := c.height - len(c.lines)
	if padLen < 0 {
		padLen = 0
	}
	padTop := 0
	switch c.vAlign {
	case VAlignCenter:
		padTop = (padLen + 1) / 2
	case VAlignBottom:
		padTop = padLen
	}
	line := req.pos.line
	if line < padTop || line >= padTop+len(c.lines) {
		return c.drawEmpty(req.spanning)
	}
	forceTruncate := len(c.lines) > c.height && line+1 >= c.height
	return c.drawLine(line-padTop, forceTruncate, req.spanning)
}

func (c *drawCell) drawTop() string {
	var b strings.Builder
	for offset, width := range c.widths {
		b.WriteString(c.topLeftChar(offset))
		b.WriteString(strings.Repeat("─", width))
	}
	if c.drawRight {
		if c.yPos == 0 {
			b.WriteString("┐")
		} else {
			b.WriteString("┤")
		}
	}
	return b.String()
}

func (c *drawCell) topLeftChar(offset int) string {
	x := c.xPos + offset
	if c.yPos == 0 {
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
	left := "┼"
	if offset != 0 {
		left = "┴"
	}
	if c.cells != nil {
		spanAbove := false
		if c.yPos-1 < len(c.cells) && x < len(c.cells[c.yPos-1]) {
			_, spanAbove = c.cells[c.yPos-1][x].(*colSpanCell)
		}
		if spanAbove {
			if offset == 0 {
				left = "┬"
			} else {
				left = "─"
			}
		}
		if offset == 0 {
			i := 1
			for x-i >= 0 {
				if _, ok := c.cells[c.yPos][x-i].(*colSpanCell); ok {
					i++
				} else {
					break
				}
			}
			if x-i >= 0 {
				if _, ok := c.cells[c.yPos][x-i].(*rowSpanCell); ok {
					left = "├"
				}
			}
		}
	}
	return left
}

func (c *drawCell) drawBottom() string {
	var b strings.Builder
	if c.xPos == 0 {
		b.WriteString("└")
	} else {
		b.WriteString("┴")
	}
	b.WriteString(strings.Repeat("─", c.width))
	if c.drawRight {
		b.WriteString("┘")
	}
	return b.String()
}

func (c *drawCell) leftChar(spanning int) string {
	left := "│"
	if c.xPos != 0 && spanning != 0 && c.cells != nil {
		cellLeft := c.cells[c.yPos+spanning][c.xPos-1]
		for {
			placeholder, ok := cellLeft.(*colSpanCell)
			if !ok {
				break
			}
			cellLeft = c.cells[placeholder.yPos][placeholder.xPos-1]
		}
		if _, isRowSpan := cellLeft.(*rowSpanCell); !isRowSpan {
			left = "┤"
		}
	}
	return left
}

func (c *drawCell) drawLine(line int, forceTruncate bool, spanning int) string {
	right := ""
	if c.drawRight {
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
	return c.leftChar(spanning) + " " + content + " " + right
}

func (c *drawCell) drawEmpty(spanning int) string {
	right := ""
	if c.drawRight {
		right = "│"
	}
	return c.leftChar(spanning) + strings.Repeat(" ", c.width) + right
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
