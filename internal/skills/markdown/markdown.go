// Package markdown reads the parts of a Markdown page that the skills check: its links and
// images, its headings and the lines inside code blocks. It parses with goldmark (CommonMark).
package markdown

import (
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Link is the destination of a link or an image, with its line, counted from 1.
type Link struct {
	Line  int
	Dest  string
	Image bool
}

// Heading is a heading with its level and its source text, as written.
type Heading struct {
	Line  int
	Level int
	Text  string
}

// Page holds what the skills need of one Markdown page.
type Page struct {
	Links    []Link
	Headings []Heading
	Code     map[int]bool // the lines inside fenced or indented code blocks
}

// Parse reads src.
func Parse(src []byte) *Page {
	p := &Page{Code: map[int]bool{}}
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	lineOf := func(off int) int { n, _ := slices.BinarySearch(starts, off+1); return n }
	_ = ast.Walk(goldmark.DefaultParser().Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			h := Heading{Level: n.Level}
			var raw []string
			for i := 0; i < n.Lines().Len(); i++ {
				if i == 0 {
					h.Line = lineOf(n.Lines().At(0).Start)
				}
				seg := n.Lines().At(i)
				raw = append(raw, strings.TrimSpace(string(seg.Value(src))))
			}
			h.Text = strings.Join(raw, " ")
			p.Headings = append(p.Headings, h)
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				p.Code[lineOf(n.Lines().At(i).Start)] = true
			}
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			p.Links = append(p.Links, Link{lineOf(max(n.Pos(), 0)), string(n.Destination), false})
		case *ast.Image:
			p.Links = append(p.Links, Link{lineOf(max(n.Pos(), 0)), string(n.Destination), true})
		}
		return ast.WalkContinue, nil
	})
	return p
}
