package explain

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/is-equal/nudge/internal/skills/cli"
	"github.com/is-equal/nudge/internal/skills/markdown"
)

const svgUsage = `usage: nudge explain check-svg [--docs DIR] [--png DIR] [-v] [--max-width N] [--font FONT]
                               [--background COLOR] [SVG ...]

Check hand-written SVG diagrams against the project's diagram conventions.

Run it from the repository root. Without files it checks every SVG under the docs folder. It
prints SVG: FILE PROBLEM for each file rule that fails. With --png it renders each file with
rsvg-convert into DIR, so you can look at the image. Text widths are estimates (8 px a character
at 14 px bold, 6.5 px at 12 px), so a layout finding near a limit needs a look at the rendered
image. Exit code 1 means at least one file rule failed.

` + docsFlagHelp + `  --png DIR    render each file to DIR with rsvg-convert
  -v, --verbose
               also print the layout estimates
  --max-width N
               the largest viewBox width (default: 960; 0: no check)
  --font FONT  a font that the root font-family must name (default: no check)
  --background COLOR
               the color of the first rect (default: #FFFFFF; none: no check)
`

const (
	svgNS         = "http://www.w3.org/2000/svg"
	minBoxGap     = 20
	minTextMargin = 12
	minArrow      = 80
	labelGap      = 20
)

// No script, no external file and no link: a docs viewer shows an SVG as an image.
var forbidden = map[string]bool{"script": true, "foreignObject": true, "image": true, "a": true}

var inheritedAttrs = []string{"font-size", "font-weight", "text-anchor", "stroke", "fill", "stroke-dasharray"}

var (
	numberRe    = regexp.MustCompile(`^\s*(-?\d*\.?\d+(?:e-?\d+)?)\s*(?:px)?\s*$`)
	pathToken   = regexp.MustCompile(`[MmHhVvLlZzAaCcQqSsTt]|-?\d*\.?\d+(?:e-?\d+)?`)
	translateRe = regexp.MustCompile(`^\s*translate\(\s*(-?[\d.]+)[\s,]*(-?[\d.]*)\s*\)`)
	externalURL = regexp.MustCompile(`url\(\s*['"]?([^#'"\s]|$)|@import`)
)

// element is an element of the SVG with its own text and its children, as encoding/xml decodes
// any element.
type element struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Text     string     `xml:",chardata"`
	Children []*element `xml:",any"`
}

func (e *element) get(key string) (string, bool) {
	for _, a := range e.Attrs {
		if a.Name.Space == "" && a.Name.Local == key {
			return a.Value, true
		}
	}
	return "", false
}

func (e *element) attr(key string) string { v, _ := e.get(key); return v }
func (e *element) num(key string) float64 { return number(e.attr(key), 0) }

func (e *element) isSVG(local string) bool {
	return e.XMLName.Space == svgNS && e.XMLName.Local == local
}

func (e *element) walk(fn func(*element)) {
	fn(e)
	for _, c := range e.Children {
		c.walk(fn)
	}
}

// allText is the text of the element and of its descendants.
func (e *element) allText() string {
	s := e.Text
	for _, c := range e.Children {
		s += c.allText()
	}
	return s
}

func parseSVG(data []byte) (*element, error) {
	var root element
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	return &root, nil
}

// number is the number of an attribute; def for a missing or relative value.
func number(value string, def float64) float64 {
	if m := numberRe.FindStringSubmatch(value); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			return v
		}
	}
	return def
}

func viewBox(root *element) []float64 {
	parts := strings.FieldsFunc(root.attr("viewBox"), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(parts) != 4 {
		return nil
	}
	view := make([]float64, 4)
	for i, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return nil
		}
		view[i] = v
	}
	return view
}

type rect struct {
	x0, y0, x1, y1 float64
	group          bool
}

type label struct {
	s    string
	r    rect
	size float64
}

type segment [4]float64

type drawing struct {
	view         []float64
	texts        []label
	boxes, masks []rect
	segments     []segment
}

type style struct {
	attrs  map[string]string
	dx, dy float64
}

// pathSegments returns the straight segments of a path; arcs and curves only move the pen. It
// stops at the first token that does not fit.
func pathSegments(d string) []segment {
	tokens := pathToken.FindAllString(d, -1)
	var segs []segment
	var x, y, sx, sy float64
	cmd := byte(0)
	num := func(i int) (float64, bool) {
		if i >= len(tokens) {
			return 0, false
		}
		v, err := strconv.ParseFloat(tokens[i], 64)
		return v, err == nil
	}
	sizes := map[byte]int{'A': 7, 'C': 6, 'S': 4, 'Q': 4, 'T': 2}
	for i := 0; i < len(tokens); {
		if t := tokens[i]; len(t) == 1 && (t[0] >= 'A' && t[0] <= 'Z' || t[0] >= 'a' && t[0] <= 'z') {
			cmd, i = t[0], i+1
			if cmd == 'Z' || cmd == 'z' {
				segs = append(segs, segment{x, y, sx, sy})
				x, y = sx, sy
			}
			continue
		}
		up := cmd &^ 0x20 // upper case
		ox, oy := 0.0, 0.0
		if cmd >= 'a' {
			ox, oy = x, y
		}
		switch {
		case cmd == 0:
			return segs
		case up == 'M' || up == 'L':
			nx, ok1 := num(i)
			ny, ok2 := num(i + 1)
			if !ok1 || !ok2 {
				return segs
			}
			i += 2
			nx, ny = nx+ox, ny+oy
			if up == 'L' {
				segs = append(segs, segment{x, y, nx, ny})
			} else {
				// After a move, more pairs are lines.
				sx, sy, cmd = nx, ny, cmd-('M'-'L')
			}
			x, y = nx, ny
		case up == 'H' || up == 'V':
			v, _ := num(i)
			i++
			if up == 'H' {
				segs = append(segs, segment{x, y, v + ox, y})
				x = v + ox
			} else {
				segs = append(segs, segment{x, y, x, v + oy})
				y = v + oy
			}
		case sizes[up] > 0:
			n := sizes[up]
			ex, ok1 := num(i + n - 2)
			ey, ok2 := num(i + n - 1)
			if !ok1 || !ok2 {
				return segs
			}
			i += n
			x, y = ex+ox, ey+oy
		default:
			i++
		}
	}
	return segs
}

func (d *drawing) walk(e *element, in style) {
	tag := e.XMLName.Local
	if tag == "defs" || tag == "marker" || tag == "title" {
		return
	}
	st := style{attrs: maps.Clone(in.attrs), dx: in.dx, dy: in.dy}
	if m := translateRe.FindStringSubmatch(e.attr("transform")); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			st.dx, st.dy = in.dx+v, in.dy+number(m[2], 0)
		}
	}
	for _, k := range inheritedAttrs {
		if v, ok := e.get(k); ok {
			st.attrs[k] = v
		}
	}
	stroke, hasStroke := st.attrs["stroke"]
	hasStroke = hasStroke && stroke != "none"
	switch tag {
	case "text":
		s := e.allText()
		size := number(st.attrs["font-size"], 14)
		w := float64(utf8.RuneCountInString(s)) * size * (6.5 / 12)
		if fw := st.attrs["font-weight"]; fw == "700" || fw == "bold" {
			w = float64(utf8.RuneCountInString(s)) * size * (8.0 / 14)
		}
		x, y := e.num("x")+st.dx, e.num("y")+st.dy
		switch st.attrs["text-anchor"] {
		case "middle":
			x -= w / 2
		case "end":
			x -= w
		}
		d.texts = append(d.texts, label{s, rect{x0: x, y0: y - 0.72*size, x1: x + w, y1: y + 0.2*size}, size})
	case "rect":
		if d.isBackground(e) {
			break
		}
		x, y := e.num("x")+st.dx, e.num("y")+st.dy
		r := rect{x0: x, y0: y, x1: x + e.num("width"), y1: y + e.num("height")}
		if !hasStroke {
			// A rect without a stroke paints over a line, for example behind a frame title.
			d.masks = append(d.masks, r)
			break
		}
		_, dashed := st.attrs["stroke-dasharray"]
		r.group = e.num("rx") >= 14 || dashed
		d.boxes = append(d.boxes, r)
	case "path":
		// An open path with a stroke is a line; a closed one or one with an arc is a shape.
		p := e.attr("d")
		if hasStroke && (st.attrs["fill"] == "none" || !strings.ContainsAny(p, "ZzAa")) {
			d.add(pathSegments(p), st)
		}
	case "line":
		d.add([]segment{{e.num("x1"), e.num("y1"), e.num("x2"), e.num("y2")}}, st)
	}
	for _, c := range e.Children {
		d.walk(c, st)
	}
}

func (d *drawing) add(segs []segment, st style) {
	for _, s := range segs {
		d.segments = append(d.segments, segment{s[0] + st.dx, s[1] + st.dy, s[2] + st.dx, s[3] + st.dy})
	}
}

// isBackground: the background is a rect at 0,0 that covers the whole view.
func (d *drawing) isBackground(e *element) bool {
	covers := func(key string, size float64) bool {
		return strings.TrimSpace(e.attr(key)) == "100%" || e.num(key) >= size
	}
	return e.num("x") == 0 && e.num("y") == 0 && covers("width", d.view[2]) && covers("height", d.view[3])
}

func fullColor(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if len(c) == 4 && c[0] == '#' && strings.Trim(c[1:], "0123456789ABCDEF") == "" {
		return string([]byte{'#', c[1], c[1], c[2], c[2], c[3], c[3]})
	}
	if v, ok := map[string]string{"WHITE": "#FFFFFF", "BLACK": "#000000"}[c]; ok {
		return v
	}
	return c
}

type svgRules struct {
	maxWidth         float64
	font, background string
}

// fileRules checks the file rules of the diagram conventions: size, accessibility, background,
// font, ids.
func fileRules(root *element, rules svgRules) []string {
	var problems []string
	add := func(f string, a ...any) { problems = append(problems, fmt.Sprintf(f, a...)) }
	view := viewBox(root)
	if view == nil {
		add("root has no valid viewBox")
	} else if rules.maxWidth > 0 && view[2] > rules.maxWidth {
		add("viewBox width %.0f > %g", view[2], rules.maxWidth)
	}
	if root.attr("role") != "img" {
		add(`root has no role="img"`)
	}
	if root.attr("aria-label") == "" {
		add("root has no aria-label")
	}
	if len(root.Children) == 0 || !root.Children[0].isSVG("title") {
		add("first child is not <title>")
	}
	var bg *element
	for _, c := range root.Children {
		if c.isSVG("rect") {
			bg = c
			break
		}
	}
	if rules.background != "" && (bg == nil || fullColor(bg.attr("fill")) != fullColor(rules.background) || bg.num("x") != 0 || bg.num("y") != 0) {
		add("first rect is not the %s background", rules.background)
	}
	if rules.font != "" && !strings.Contains(root.attr("font-family"), rules.font) {
		add("root font-family does not name %s", rules.font)
	}
	root.walk(func(e *element) {
		tag := e.XMLName.Local
		if forbidden[tag] {
			add("forbidden element <%s>", tag)
		}
		external := false
		values := []string{e.Text}
		for _, a := range e.Attrs {
			external = external || strings.HasSuffix(a.Name.Local, "href") && !strings.HasPrefix(a.Value, "#")
			values = append(values, a.Value)
		}
		if external {
			add("external reference in <%s>", tag)
		} else if externalURL.MatchString(strings.Join(values, " ")) {
			add("external url() or @import in <%s>", tag)
		}
	})
	prefixes := map[string]bool{}
	noPrefix := false
	for _, id := range svgIDs(root) {
		if p, _, ok := strings.Cut(id, "-"); ok {
			prefixes[p] = true
		} else {
			noPrefix = true
		}
	}
	if noPrefix {
		add(`an id has no "<prefix>-" form`)
	}
	if len(prefixes) > 1 {
		add("ids use more than one prefix: %s", strings.Join(slices.Sorted(maps.Keys(prefixes)), ", "))
	}
	return problems
}

// svgIDs returns the ids of the elements, in document order.
func svgIDs(root *element) []string {
	var ids []string
	root.walk(func(e *element) {
		if id := e.attr("id"); id != "" {
			ids = append(ids, id)
		}
	})
	return ids
}

func inside(t, b rect) bool {
	cx, cy := (t.x0+t.x1)/2, (t.y0+t.y1)/2
	return b.x0 < cx && cx < b.x1 && b.y0 < cy && cy < b.y1
}

func anyInside(t rect, rs []rect) bool {
	for _, r := range rs {
		if inside(t, r) {
			return true
		}
	}
	return false
}

func span(a, b float64) (float64, float64) { return min(a, b), max(a, b) }

func distance(s segment, t rect) float64 {
	x0, x1 := span(s[0], s[2])
	y0, y1 := span(s[1], s[3])
	return math.Hypot(max(t.x0-x1, x0-t.x1, 0), max(t.y0-y1, y0-t.y1, 0))
}

// layoutRules estimates the layout and text rules: margins, overlaps, crossings, gaps, labels.
func layoutRules(d *drawing) []string {
	var out []string
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	var boxes []rect
	for _, b := range d.boxes {
		if !b.group {
			boxes = append(boxes, b)
		}
	}
	for _, t := range d.texts {
		if t.r.x1 > d.view[2]-4 || t.r.x0 < 4 || t.r.y1 > d.view[3]-4 {
			add("text out of view %q", t.s)
		}
		for _, b := range boxes {
			if margin := min(t.r.x0-b.x0, b.x1-t.r.x1); inside(t.r, b) && margin < minTextMargin {
				add("text %.0f px from box edge %q", margin, t.s)
			}
		}
		if anyInside(t.r, d.masks) {
			continue
		}
		for _, s := range d.segments {
			if distance(s, t.r) < 4 {
				add("text on a line %q", t.s)
				break
			}
		}
	}
	for i, a := range d.texts {
		for _, b := range d.texts[i+1:] {
			if a.r.x0 < b.r.x1 && b.r.x0 < a.r.x1 && a.r.y0 < b.r.y1 && b.r.y0 < a.r.y1 {
				add("texts overlap %q %q", a.s, b.s)
			}
		}
	}
	for _, s := range d.segments {
		x0, x1 := span(s[0], s[2])
		y0, y1 := span(s[1], s[3])
		for _, b := range boxes {
			divider := b.x0-1 <= x0 && x1 <= b.x1+1 && b.y0-1 <= y0 && y1 <= b.y1+1
			if !divider && x0 < b.x1-1 && x1 > b.x0+1 && y0 < b.y1-1 && y1 > b.y0+1 {
				add("line crosses box at (%.0f,%.0f)", b.x0, b.y0)
			}
		}
	}
	for i, a := range boxes {
		for _, b := range boxes[i+1:] {
			if gap := max(b.x0-a.x1, a.x0-b.x1, b.y0-a.y1, a.y0-b.y1); 0 <= gap && gap < minBoxGap {
				add("boxes %.0f px apart at (%.0f,%.0f) and (%.0f,%.0f)", gap, a.x0, a.y0, b.x0, b.y0)
			}
		}
	}
	return append(out, labelRules(d, boxes)...)
}

// labelRules: an arrow label needs its arrow to be long enough for the label and its clearance.
func labelRules(d *drawing, boxes []rect) []string {
	touches := func(px, py float64) bool {
		for _, b := range boxes {
			if b.x0-3 <= px && px <= b.x1+3 && b.y0-3 <= py && py <= b.y1+3 {
				return true
			}
		}
		return false
	}
	var out []string
	for _, t := range d.texts {
		if t.size > 12 || anyInside(t.r, boxes) {
			continue
		}
		found, gap := false, 0.0
		var best segment
		for _, s := range d.segments {
			lo, hi := span(s[0], s[2])
			if s[1] != s[3] || s[0] == s[2] || t.r.x1 < lo-2 || t.r.x0 > hi+2 {
				continue
			}
			g := 0.0
			if !(t.r.y0-1 <= s[1] && s[1] <= t.r.y1+1) {
				g = min(math.Abs(s[1]-t.r.y1), math.Abs(t.r.y0-s[1]))
			}
			if g <= 12 && (!found || g < gap) {
				found, gap, best = true, g, s
			}
		}
		if !found {
			continue
		}
		var problems []string
		length, needed := math.Abs(best[2]-best[0]), max(minArrow, t.r.x1-t.r.x0+2*labelGap)
		if touches(best[0], best[1]) && touches(best[2], best[3]) && length < needed-0.5 {
			problems = append(problems, fmt.Sprintf("arrow %.0f < %.0f", length, needed))
		}
		if gap > 8 {
			problems = append(problems, fmt.Sprintf("label %.0f px from its line", gap))
		}
		if len(problems) > 0 {
			out = append(out, fmt.Sprintf("label %q: %s", t.s, strings.Join(problems, ", ")))
		}
	}
	return out
}

func render(file, dir string) string {
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		return "rsvg-convert not found; install it with `brew install librsvg` on macOS or `apt install librsvg2-bin` on Debian and Ubuntu"
	}
	// The whole path names the PNG, because two folders can hold an SVG of the same name.
	name := strings.TrimSuffix(strings.ReplaceAll(relPath(file), "/", "__"), ".svg") + ".png"
	var stderr bytes.Buffer
	cmd := exec.Command("rsvg-convert", "-z", "1", file, "-o", filepath.Join(dir, name))
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil && stderr.Len() == 0 {
		return err.Error()
	}
	return strings.TrimSpace(stderr.String())
}

// filesUnder lists the SVGs and the Markdown pages under dir, hidden names left out, sorted.
func filesUnder(dir string) (svgs, pages []string) {
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case p != dir && strings.HasPrefix(e.Name(), "."):
			if e.IsDir() {
				return filepath.SkipDir
			}
		case e.IsDir():
		case strings.HasSuffix(p, ".svg"):
			svgs = append(svgs, filepath.ToSlash(p))
		case strings.HasSuffix(p, ".md"):
			pages = append(pages, filepath.ToSlash(p))
		}
		return nil
	})
	return svgs, pages
}

// sharedIDs: two SVGs on one page must not share an id, because the second one breaks.
func sharedIDs(stdout io.Writer, ids map[string][]string, checked map[string]bool, pages []string) int {
	failed := 0
	for _, page := range pages {
		src, _ := readText(page)
		seen := map[string]string{}
		for _, l := range markdown.Parse(src).Links {
			if !l.Image || !strings.HasSuffix(l.Dest, ".svg") || urlScheme.MatchString(l.Dest) {
				continue
			}
			svg := relPath(path.Join(path.Dir(page), l.Dest))
			for _, id := range ids[svg] {
				first, ok := seen[id]
				if !ok {
					seen[id] = svg
				} else if first != svg && (checked[svg] || checked[first]) {
					fmt.Fprintf(stdout, "%s: id %q is in %s and %s\n", page, id, first, svg)
					failed++
				}
			}
		}
	}
	return failed
}

func checkSVG(args []string, stdout, stderr io.Writer) int {
	c := cli.New("nudge explain check-svg", svgUsage)
	docsFlag := c.String("docs", "", "")
	png := c.String("png", "", "")
	var verbose bool
	c.BoolVar(&verbose, "v", false, "")
	c.BoolVar(&verbose, "verbose", false, "")
	maxWidth := c.Float64("max-width", 960, "")
	font := c.String("font", "", "")
	background := c.String("background", "#FFFFFF", "")
	files, code, ok := c.Parse(args, stdout, stderr)
	if !ok {
		return code
	}
	docs := docsRoot(*docsFlag)
	rules := svgRules{maxWidth: *maxWidth, font: *font, background: *background}
	if rules.background == "none" {
		rules.background = ""
	}
	svgs, pages := filesUnder(docs)
	if len(files) == 0 {
		files = svgs
	}
	if *png != "" {
		if err := os.MkdirAll(*png, 0o755); err != nil {
			fmt.Fprintf(stderr, "nudge explain check-svg: %v\n", err)
			return 2
		}
	}
	failed, ids, checked := 0, map[string][]string{}, map[string]bool{}
	for _, file := range files {
		checked[relPath(file)] = true
		data, err := os.ReadFile(file)
		var root *element
		if err == nil {
			root, err = parseSVG(data)
		}
		if err != nil {
			fmt.Fprintf(stdout, "%s: FILE not valid XML: %v\n", file, err)
			failed++
			continue
		}
		problems := fileRules(root, rules)
		ids[relPath(file)] = svgIDs(root)
		if *png != "" {
			if e := render(file, *png); e != "" {
				problems = append(problems, "render: "+e)
			}
		}
		var estimates []string
		if view := viewBox(root); view != nil {
			d := &drawing{view: view}
			d.walk(root, style{attrs: map[string]string{}})
			estimates = layoutRules(d)
		}
		if len(problems) > 0 {
			failed++
		}
		for _, p := range problems {
			fmt.Fprintf(stdout, "%s: FILE %s\n", file, p)
		}
		if verbose {
			for _, e := range estimates {
				fmt.Fprintf(stdout, "%s: layout %s\n", file, e)
			}
		} else if len(estimates) > 0 {
			fmt.Fprintf(stdout, "%s: %d layout estimates (run with -v)\n", file, len(estimates))
		}
	}
	// The SVGs that were not checked still count for the ids that a page shares.
	for _, other := range svgs {
		if _, ok := ids[other]; !ok {
			if data, err := os.ReadFile(other); err == nil {
				if root, err := parseSVG(data); err == nil {
					ids[other] = svgIDs(root)
				}
			}
		}
	}
	failed += sharedIDs(stdout, ids, checked, pages)
	fmt.Fprintf(stderr, "%d files, %d with file-rule problems\n", len(files), failed)
	if failed > 0 {
		return 1
	}
	return 0
}
