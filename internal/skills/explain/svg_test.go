package explain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 200" role="img" ` +
	`aria-label="Two parts" font-family="Inter, sans-serif">` +
	`<title>Parts</title><rect width="400" height="200" rx="16" fill="#FFFFFF"/>{extra}</svg>`

func svg(extra string, replace ...string) string {
	s := strings.Replace(goodSVG, "{extra}", extra, 1)
	for i := 0; i+1 < len(replace); i += 2 {
		s = strings.Replace(s, replace[i], replace[i+1], 1)
	}
	return s
}

func TestCheckSVGReportsEachFileRule(t *testing.T) {
	cases := []struct {
		name string
		svg  string
		args []string
		code int
		out  string
	}{
		{"a clean file passes", svg(""), nil, 0, ""},
		{"a script element is forbidden", svg("<script>alert(1)</script>"), nil, 1,
			lines("a.svg: FILE forbidden element <script>")},
		{"an image, a link and a foreign object are forbidden",
			svg(`<image href="#x"/><a href="#y"/><foreignObject/>`), nil, 1,
			lines("a.svg: FILE forbidden element <image>", "a.svg: FILE forbidden element <a>", "a.svg: FILE forbidden element <foreignObject>")},
		{"an external reference is forbidden", svg(`<use xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="other.svg#x"/>`), nil, 1,
			lines("a.svg: FILE external reference in <use>")},
		{"an external url and an import are forbidden, a local url is not",
			svg(`<g fill="url(#x-g)"/><g fill="url('#x-g')"/><g fill="url(http://x.org/p)"/><style>@import "x.css";</style>`), nil, 1,
			lines("a.svg: FILE external url() or @import in <g>", "a.svg: FILE external url() or @import in <style>")},
		{"the font is a flag", svg(""), []string{"--font", "Hanken Grotesk"}, 1,
			lines("a.svg: FILE root font-family does not name Hanken Grotesk")},
		{"a named font passes", svg(""), []string{"--font", "Inter"}, 0, ""},
		{"a wide file fails", svg("", "0 0 400 200", "0 0 2000 200"), nil, 1,
			lines("a.svg: FILE viewBox width 2000 > 960")},
		{"the width check can be turned off", svg("", "0 0 400 200", "0 0 2000 200"), []string{"--max-width", "0"}, 0, ""},
		{"a file without a view box fails", svg("", `viewBox="0 0 400 200" `, ""), nil, 1,
			lines("a.svg: FILE root has no valid viewBox")},
		{"relative sizes and commas in the view box do not stop the run",
			svg("", `width="400" height="200"`, `width="100%" height="100%"`, "0 0 400 200", "0,0,400,200"), nil, 0, ""},
		{"the root needs a role and a label", svg("", ` role="img" aria-label="Two parts"`, ""), nil, 1,
			lines(`a.svg: FILE root has no role="img"`, "a.svg: FILE root has no aria-label")},
		{"the first child is the title", svg("", "<title>Parts</title>", ""), nil, 1,
			lines("a.svg: FILE first child is not <title>")},
		{"the first rect is the background", svg("", `fill="#FFFFFF"`, `fill="#000"`), nil, 1,
			lines("a.svg: FILE first rect is not the #FFFFFF background")},
		{"a short color and a name are the same color", svg("", `fill="#FFFFFF"`, `fill="white"`), []string{"--background", "#fff"}, 0, ""},
		{"the background check can be turned off", svg("", `fill="#FFFFFF"`, `fill="#000"`), []string{"--background", "none"}, 0, ""},
		{"ids need one prefix", svg(`<g id="a-1"/><g id="b-1"/><g id="plain"/>`), nil, 1,
			lines(`a.svg: FILE an id has no "<prefix>-" form`, "a.svg: FILE ids use more than one prefix: a, b")},
		{"a file that is not XML fails", "<svg><g></svg>", nil, 1, ""},
		{"a text on a line is an estimate in a small diagram",
			svg(`<path d="M10 100H390" stroke="#000"/><text x="100" y="104">onit</text>`), []string{"-v"}, 0,
			lines(`a.svg: layout text on a line "onit"`)},
		{"the estimates are counted without -v",
			svg(`<path d="M10 100H390" stroke="#000"/><text x="100" y="104">onit</text>`), nil, 0,
			lines("a.svg: 1 layout estimates (run with -v)")},
		{"a text out of view, near a box edge and over another text are estimates",
			svg(`<text x="380" y="50">far out</text><rect x="20" y="120" width="100" height="40" stroke="#000"/>` +
				`<text x="24" y="140">edge</text><text x="24" y="145">over</text>`), []string{"-v"}, 0,
			lines(`a.svg: layout text out of view "far out"`, `a.svg: layout text 4 px from box edge "edge"`,
				`a.svg: layout text 4 px from box edge "over"`, `a.svg: layout texts overlap "edge" "over"`)},
		{"a line across a box and boxes too close are estimates",
			svg(`<g stroke="#000" transform="translate(10,0)"><rect x="20" y="20" width="60" height="40"/>` +
				`<rect x="90" y="20" width="60" height="40"/><line x1="0" y1="40" x2="200" y2="40"/></g>`), []string{"-v"}, 0,
			lines("a.svg: layout line crosses box at (30,20)", "a.svg: layout line crosses box at (100,20)",
				"a.svg: layout boxes 10 px apart at (30,20) and (100,20)")},
		{"an arrow label needs a long enough arrow near it",
			svg(`<g stroke="#000"><rect x="20" y="20" width="60" height="40"/><rect x="120" y="20" width="60" height="40"/>` +
				`<path d="M80 40 H120" fill="none"/></g><text x="85" y="28" font-size="12">calls</text>`), []string{"-v"}, 0,
			lines(`a.svg: layout label "calls": arrow 40 < 80, label 10 px from its line`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			newProject(t, map[string]string{"a.svg": c.svg})
			if c.out == "" && c.code == 1 {
				code, out, _ := run("check-svg", "a.svg")
				if code != 1 || !strings.HasPrefix(out, "a.svg: FILE not valid XML: ") {
					t.Fatalf("code %d, stdout %q", code, out)
				}
				return
			}
			expectRun(t, c.code, c.out, append([]string{"check-svg"}, append(c.args, "a.svg")...)...)
		})
	}
}

func TestCheckSVGFindsTheDiagramsOfTheDocs(t *testing.T) {
	newProject(t, map[string]string{"docs/b.svg": svg("<script/>"), "docs/sub/a.svg": svg(""), "docs/.hidden/c.svg": "x"})
	_, errOut := expectRun(t, 1, lines("docs/b.svg: FILE forbidden element <script>"), "check-svg")
	if errOut != "2 files, 1 with file-rule problems\n" {
		t.Fatalf("stderr %q", errOut)
	}
}

func TestCheckSVGFindsAnIdThatTwoDiagramsOfAPageShare(t *testing.T) {
	marker := `<defs><marker id="x-a"/></defs>`
	files := map[string]string{"docs/diagrams/a.svg": svg(marker), "docs/diagrams/b.svg": svg(marker),
		"docs/page.md": "![a](diagrams/a.svg)\n![b](diagrams/b.svg)\n"}
	want := lines(`docs/page.md: id "x-a" is in docs/diagrams/a.svg and docs/diagrams/b.svg`)
	t.Run("in the whole docs", func(t *testing.T) {
		newProject(t, files)
		expectRun(t, 1, want, "check-svg")
	})
	t.Run("from an absolute path of one of them", func(t *testing.T) {
		p := newProject(t, files)
		expectRun(t, 1, want, "check-svg", filepath.Join(p.dir, "docs/diagrams/a.svg"))
	})
	t.Run("not when the page shows them only in a code block", func(t *testing.T) {
		newProject(t, files)
		p := "docs/page.md"
		if err := os.WriteFile(p, []byte("```\n![a](diagrams/a.svg)\n![b](diagrams/b.svg)\n```\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		expectRun(t, 0, "", "check-svg")
	})
}

func TestCheckSVGRendersWithRsvgConvert(t *testing.T) {
	newProject(t, map[string]string{"a.svg": svg("")})
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	expectRun(t, 1, lines("a.svg: FILE render: rsvg-convert not found; install it with `brew install librsvg` on macOS or `apt install librsvg2-bin` on Debian and Ubuntu"), "check-svg", "--png", "out", "a.svg")
	script := "#!/bin/sh\n[ \"$1 $2\" = '-z 1' ] && [ \"$4\" = -o ] && : > \"$5\" && echo \"$5\" >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "rsvg-convert"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	expectRun(t, 1, lines("a.svg: FILE render: out/a.png"), "check-svg", "a.svg", "--png", "out")
	if _, err := os.Stat("out/a.png"); err != nil {
		t.Fatal(err)
	}
}
