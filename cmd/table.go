package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/datapointchris/gotermstyle"
	"golang.org/x/term"
)

// columnGap is the spaces between two columns.
const columnGap = 2

// narrowestWrap is the narrowest a column is made. Below it a path is a stack of
// fragments, and a row running past the edge reads better than that.
const narrowestWrap = 12

// table collects rows and writes them as aligned columns. At a terminal, a cell
// too long for the line wraps inside its own column. Anywhere else every cell is
// whole, because what reads a pipe or a file wants the path on one line.
type table struct {
	out io.Writer
	// width is what a row has to fit, or 0 for no limit.
	width int
	rows  [][]string
	// wrapLast is the heading of a column that wraps only once no other column can
	// give up more room. It is for a value copied off the screen, which a line break
	// spoils.
	wrapLast string
}

func newTable(out io.Writer, headings ...string) *table {
	return &table{out: out, width: tableWidth(out), rows: [][]string{headings}}
}

// tableWidth is the width of the terminal out writes to, or 0 where out is not a
// terminal.
func tableWidth(out io.Writer) int {
	file, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return 0
	}
	return gotermstyle.Columns()
}

// row adds one row, with a cell for each heading. Each cell is cleaned here, before
// the widths are measured, so that a column is as wide as what is printed in it.
func (t *table) row(cells ...any) {
	row := make([]string, len(cells))
	for i, cell := range cells {
		row[i] = oneLine(fmt.Sprint(cell))
	}
	t.rows = append(t.rows, row)
}

// flush writes the table. A tabwriter writes each cell and each run of padding as
// a write of its own, which on an unbuffered stdout is a syscall apiece, so a
// buffer collects them and sends the table at once.
func (t *table) flush() error {
	out := bufio.NewWriter(t.out)
	aligned := tabwriter.NewWriter(out, 0, 0, columnGap, ' ', 0)
	widths := t.columnWidths()
	for _, row := range t.rows {
		writeWrapped(aligned, row, widths)
	}
	if err := aligned.Flush(); err != nil {
		return err
	}
	return out.Flush()
}

// columnWidths is the width each column's cells wrap at. A column starts as wide
// as its widest cell. The widest one then narrows a step at a time until a row
// fits, so two long columns end up sharing the line rather than one taking it all.
// No column goes below narrowestWrap or its own heading, and a row that still does
// not fit runs past the edge.
func (t *table) columnWidths() []int {
	headings := t.rows[0]
	widths := make([]int, len(headings))
	total := columnGap * (len(headings) - 1)
	for i := range headings {
		for _, row := range t.rows {
			widths[i] = max(widths[i], utf8.RuneCountInString(row[i]))
		}
		total += widths[i]
	}
	if t.width == 0 {
		return widths
	}
	for ; total > t.width; total-- {
		widest, last := -1, -1
		for i, heading := range headings {
			switch {
			case widths[i] <= max(narrowestWrap, utf8.RuneCountInString(heading)):
			case heading == t.wrapLast:
				last = i
			case widest < 0 || widths[i] > widths[widest]:
				widest = i
			}
		}
		if widest < 0 {
			widest = last
		}
		if widest < 0 {
			break
		}
		widths[widest]--
	}
	return widths
}

// writeWrapped writes one row over as many lines as its tallest cell. A cell with
// fewer lines is empty on the rest, which keeps each continuation line under the
// cell it continues.
func writeWrapped(w io.Writer, row []string, widths []int) {
	cells := make([][]string, len(row))
	height := 0
	for i, cell := range row {
		cells[i] = wrapCell(cell, widths[i])
		height = max(height, len(cells[i]))
	}
	line := make([]string, len(row))
	for n := range height {
		for i, cell := range cells {
			line[i] = ""
			if n < len(cell) {
				line[i] = cell[n]
			}
		}
		writef(w, "%s\n", strings.Join(line, "\t"))
	}
}

// wrapCell splits text into lines of at most width runes that join back into
// exactly text, because a file name's spaces are part of the name. A line ends
// after a space or a slash where one falls in its second half, and is cut at width
// otherwise, so a long path breaks between its parts without leaving short lines.
func wrapCell(text string, width int) []string {
	rest := []rune(text)
	var lines []string
	for len(rest) > width {
		cut := width
		for i := width; i > width/2; i-- {
			if rest[i-1] == ' ' || rest[i-1] == '/' {
				cut = i
				break
			}
		}
		lines = append(lines, string(rest[:cut]))
		rest = rest[cut:]
	}
	return append(lines, string(rest))
}
