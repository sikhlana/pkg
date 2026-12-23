// Package readme parses module READMEs into sections by heading, checks them against the outline their directory's
// place in the repository picks, and writes an outline's skeleton. pkg's readme lint, readme new and docs all read a
// README through it, so whatever the lint accepts, docs can print.
package readme

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Document is a parsed README: its headings and tables, with their lines, over its source.
type Document struct {
	// Headings are every heading, in source order.
	Headings []Heading
	// Tables are every table, in source order.
	Tables []Table
	// Overview is the text of the paragraph after the title, without markup, or empty when there's none.
	Overview string

	source []byte
	// lineStarts holds the byte offset of each line's start, the first line's at index 0.
	lineStarts []int
	// titled reports whether the first block is a level-1 heading, and overview whether a paragraph follows it.
	titled   bool
	overview bool
}

// Heading is a heading and the section it opens, which runs to the next heading at its level or above.
type Heading struct {
	// Level is the heading's level, 1 for #.
	Level int
	// Text is the heading's text, without markup.
	Text string
	// Line is the heading's line, from 1.
	Line int

	start int
	end   int
}

// Table is a table: its header cells and the rows after its delimiter row, each with its line.
type Table struct {
	// Header holds the header row's cells' text.
	Header []string
	// Rows are the header row and the body rows, as written; the delimiter row isn't among them.
	Rows []Row

	start int
}

// Row is one table row as written in the source.
type Row struct {
	// Line is the row's line, from 1.
	Line int
	// Columns is the number of cells written on the row.
	Columns int
	// Backtick is the column of the row's first backtick, from 1, or 0 when it has none.
	Backtick int
}

// Parse parses a README's markdown, CommonMark with GitHub's tables.
func Parse(source []byte) *Document {
	doc := &Document{source: source, lineStarts: lineStarts(source)}
	root := goldmark.New(goldmark.WithExtensions(extension.Table)).Parser().Parse(text.NewReader(source))

	if first, ok := root.FirstChild().(*ast.Heading); ok && first.Level == 1 {
		doc.titled = true

		if p, isParagraph := first.NextSibling().(*ast.Paragraph); isParagraph {
			doc.overview = true
			doc.Overview = plainText(p, source)
		}
	}

	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		switch n := n.(type) {
		case *ast.Heading:
			doc.Headings = append(doc.Headings, doc.heading(n))

			return ast.WalkSkipChildren, nil
		case *extast.Table:
			doc.Tables = append(doc.Tables, doc.table(n))

			return ast.WalkSkipChildren, nil
		default:
			return ast.WalkContinue, nil
		}
	})

	for i := range doc.Headings {
		doc.Headings[i].end = len(source)

		for _, next := range doc.Headings[i+1:] {
			if next.Level <= doc.Headings[i].Level {
				doc.Headings[i].end = next.start

				break
			}
		}
	}

	return doc
}

// Title returns the README's title, the level-1 heading it starts with, if it starts with one.
func (d *Document) Title() (Heading, bool) {
	if !d.titled {
		return Heading{}, false
	}

	return d.Headings[0], true
}

// Section returns the first level-2 heading whose text is name.
func (d *Document) Section(name string) (Heading, bool) {
	for _, h := range d.Headings {
		if h.Level == 2 && h.Text == name {
			return h, true
		}
	}

	return Heading{}, false
}

// Under returns the headings inside h's section, at any depth, in source order.
func (d *Document) Under(h Heading) []Heading {
	var under []Heading

	for _, other := range d.Headings {
		if other.start > h.start && other.start < h.end {
			under = append(under, other)
		}
	}

	return under
}

// Text returns h's section as written: from the start of its heading's line to the next heading at its level or above.
func (d *Document) Text(h Heading) string {
	return string(d.source[h.start:h.end])
}

// TablesIn returns the tables inside h's section, at any depth.
func (d *Document) TablesIn(h Heading) []Table {
	var tables []Table

	for _, t := range d.Tables {
		if t.start > h.start && t.start < h.end {
			tables = append(tables, t)
		}
	}

	return tables
}

// Topic returns the form a heading's text and a topic are compared in: lowercase, with spaces and hyphens alike.
func Topic(s string) string {
	return strings.NewReplacer(" ", "-").Replace(strings.ToLower(strings.TrimSpace(s)))
}

func (d *Document) heading(n *ast.Heading) Heading {
	start := d.lineStart(n.Pos())

	return Heading{Level: n.Level, Text: plainText(n, d.source), Line: d.line(start), start: start}
}

func (d *Document) table(n *extast.Table) Table {
	t := Table{start: d.lineStart(n.Pos())}

	for row := n.FirstChild(); row != nil; row = row.NextSibling() {
		if header, ok := row.(*extast.TableHeader); ok {
			for cell := header.FirstChild(); cell != nil; cell = cell.NextSibling() {
				t.Header = append(t.Header, plainText(cell, d.source))
			}

			t.Rows = append(t.Rows, d.row(t.start))

			continue
		}

		t.Rows = append(t.Rows, d.row(d.lineStart(row.Pos())))
	}

	return t
}

// row reads the table row on the line starting at start as written, since the parser pads and cuts rows to the
// header's width.
func (d *Document) row(start int) Row {
	end := len(d.source)

	if i := bytes.IndexByte(d.source[start:], '\n'); i >= 0 {
		end = start + i
	}

	line := d.source[start:end]
	r := Row{Line: d.line(start), Columns: countCells(line)}

	if before, _, ok := bytes.Cut(line, []byte{'`'}); ok {
		r.Backtick = utf8.RuneCount(before) + 1
	}

	return r
}

// countCells counts a table row's cells as GitHub does: outer pipes are optional, and an escaped pipe is text.
func countCells(line []byte) int {
	s := strings.TrimSpace(string(line))
	s = strings.TrimPrefix(s, "|")

	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}

	cells := 1

	for i := range len(s) {
		if s[i] == '|' && (i == 0 || s[i-1] != '\\') {
			cells++
		}
	}

	return cells
}

// lineStart returns the offset of the start of the line holding offset.
func (d *Document) lineStart(offset int) int {
	return d.lineStarts[d.line(offset)-1]
}

// line returns the line, from 1, holding offset.
func (d *Document) line(offset int) int {
	i, found := slices.BinarySearch(d.lineStarts, offset)

	if found {
		return i + 1
	}

	return i
}

func lineStarts(source []byte) []int {
	starts := []int{0}

	for i, b := range source {
		if b == '\n' && i+1 < len(source) {
			starts = append(starts, i+1)
		}
	}

	return starts
}

// plainText returns a node's text without markup: its text, strings and code spans, concatenated.
func plainText(n ast.Node, source []byte) string {
	var b strings.Builder

	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		switch c := c.(type) {
		case *ast.Text:
			b.Write(c.Segment.Value(source))

			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(c.Value)
		}

		return ast.WalkContinue, nil
	})

	return strings.TrimSpace(b.String())
}
