package fsops

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/pathglob"
)

type listIn struct {
	Path           string   `json:"path,omitempty" jsonschema:"directory to list; default is the root"`
	Depth          int      `json:"depth,omitempty" jsonschema:"levels to list below the directory; default 1"`
	Pattern        string   `json:"pattern,omitempty" jsonschema:"glob on the entry name, for example *.go"`
	Glob           string   `json:"glob,omitempty" jsonschema:"only paths from the root that match, for example src/**/*.{ts,tsx}; a glob without / matches the name at any depth, and so does each {a,b} alternative without /: write ./AGENTS.md for a file of the root"`
	Types          []string `json:"types,omitempty" jsonschema:"entry types to return: file, dir, symlink"`
	ExcludeDirs    []string `json:"exclude_dirs,omitempty" jsonschema:"directory names to skip; default node_modules. .git is always skipped"`
	Sort           string   `json:"sort,omitempty" jsonschema:"path (default), or modified: newest first, with the time"`
	IncludeIgnored bool     `json:"include_ignored,omitempty" jsonschema:"also list what .gitignore ignores; default false"`
	Limit          int      `json:"limit,omitempty" jsonschema:"most entries to return; default 500"`
	Cursor         string   `json:"cursor,omitempty" jsonschema:"next_cursor of the previous response"`
}

type entryOut struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	Target string `json:"target,omitempty"`
	// Protected marks a secret file of nudge.yaml: its name is shown, its content never.
	Protected bool `json:"protected,omitempty"`
	// Modified is set only when the listing is sorted by time.
	Modified string `json:"modified,omitempty"`
}

var defaultExcludes = []string{"node_modules"}

func (f *server) addListTools() {
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_list_directory",
		Title: "List a directory",
		Description: "List the entries of a directory of the project, sorted by path or by time, down to a depth; use it instead of ls or find. Use it to learn the layout of the project before you read or search, or with glob to find files by path. " +
			"Each entry has its path, type (file, dir or symlink) and size. A symlink is listed with its target text and is never followed.\n\n" +
			"Files ignored by git are skipped when git is available. Directories named in exclude_dirs are skipped (default node_modules); .git is always skipped and a path inside it is refused, so use git-mcp for repository data. When the limit cuts the list, truncated is true and next_cursor goes into the next call.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[listIn](
		contract.At("depth", contract.Range(1, 10)),
		contract.At("sort", contract.Enum("path", "modified")),
		contract.At("types", contract.Items(1, 3)),
		contract.At("types.[]", contract.Enum("file", "dir", "symlink")),
		contract.At("limit", contract.Range(1, 2000)),
	), f.listDirectory)

	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_get_metadata",
		Title: "Get file metadata",
		Description: "Check whether paths exist and get their type, size, mode, modification time and, on request, sha256. " +
			"Use it to test existence or to get a hash without reading content. A missing path is not an error: it returns exists false. " +
			"A symlink is reported as a symlink with its target text and is never followed.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[metaIn](
		contract.At("paths", contract.MinItems(1)),
	), f.getMetadata)
}

func (f *server) listDirectory(ctx context.Context, c *contract.Call, in listIn) contract.Result {
	skip, e := decodeCursor(in.Cursor)
	if e != nil {
		return contract.Fail("Invalid cursor", e)
	}
	if _, err := path.Match(in.Pattern, ""); err != nil {
		return contract.Fail("Invalid pattern", contract.Errorf(contract.InvalidArgument, "pattern is not a valid glob: %v", err))
	}
	start, e := f.locateReadable(reading(c), in.Path)
	if e != nil {
		return contract.Fail("Invalid path", e)
	}
	if st, err := start.root.Stat(start.rel); err != nil {
		return contract.Fail("Cannot list", fsError(err, in.Path))
	} else if !st.IsDir() {
		return contract.Fail("Cannot list", contract.Errorf(contract.InvalidState, "the path is not a directory").On(in.Path))
	}
	glob, err := pathglob.Compile(in.Glob)
	if err != nil {
		return contract.Fail("Invalid glob", contract.Errorf(contract.InvalidArgument, "glob is not valid: %v", err))
	}
	l := lister{f: f, in: in, start: start, glob: glob, skip: skip, limit: or(in.Limit, 500), depth: or(in.Depth, 1), room: f.responseBudget() - envelopeReserve, secretAt: f.walkSecret(start)}
	l.excludes = in.ExcludeDirs
	if l.excludes == nil {
		l.excludes = defaultExcludes
	}
	var ignoreMode, ignoreWarn string
	l.ignores, ignoreMode, ignoreWarn = f.ignoreFor(ctx, start, in.IncludeIgnored)
	l.walk(ctx)
	if l.tooBig != nil {
		return contract.Fail("Entry too large", l.tooBig)
	}
	data := map[string]any{"entries": l.out, "truncated": l.truncated}
	if ignoreMode != "" {
		data["ignore"] = ignoreMode
	}
	if l.truncated {
		data["next_cursor"] = encodeCursor(skip + len(l.out))
	}
	res := contract.OK(fmt.Sprintf("Listed %d entries", len(l.out)), data)
	res.Warnings = l.bad.warning()
	res.Warnings = append(res.Warnings, l.ignores.warning()...)
	if ignoreWarn != "" {
		res.Warnings = append(res.Warnings, ignoreWarn)
	}
	res.Resources = []string{f.display(start)}
	return res
}

func or(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

type lister struct {
	f         *server
	in        listIn
	start     loc
	glob      *pathglob.Glob
	ignores   *ignores
	excludes  []string
	skip      int
	limit     int
	depth     int
	seen      int
	out       []entryOut
	truncated bool
	tooBig    *contract.Error
	bad       unreadable
	room      int
	secretAt  func(loc) bool
}

type found struct {
	p   string
	d   fs.DirEntry
	mod time.Time
}

func (l *lister) walk(ctx context.Context) {
	l.out = []entryOut{}
	byTime := l.in.Sort == "modified"
	var all []found
	base := l.start.fsPath()
	_ = fs.WalkDir(l.start.root.FS(), base, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			l.truncated = true // stopped by the time limit; the call reports the timeout
			return fs.SkipAll
		}
		if err != nil {
			l.bad.add(l.f.display(loc{root: l.start.root, dir: l.start.dir, rel: filepath.FromSlash(p)}))
			return nil
		}
		if p == base {
			return nil
		}
		if skipped(d, l.excludes) || l.ignores.has(p, d.IsDir()) {
			return skipEntry(d)
		}
		depth := strings.Count(strings.TrimPrefix(strings.TrimPrefix(p, base), "/"), "/") + 1
		if base == "." {
			depth = strings.Count(p, "/") + 1
		}
		skipDir := error(nil)
		if d.IsDir() && depth >= l.depth {
			skipDir = fs.SkipDir
		}
		if d.IsDir() && skipDir == nil {
			l.ignores.enter(ctx, l.start.root, p)
		}
		if !l.matches(p, d) {
			return skipDir
		}
		if byTime {
			info, err := d.Info()
			if err != nil {
				l.bad.add(l.f.display(loc{root: l.start.root, dir: l.start.dir, rel: filepath.FromSlash(p)}))
				return skipDir
			}
			all = append(all, found{p, d, info.ModTime()})
			return skipDir
		}
		if l.page(found{p: p, d: d}) {
			return fs.SkipAll
		}
		return skipDir
	})
	if byTime {
		slices.SortStableFunc(all, func(a, b found) int { return b.mod.Compare(a.mod) })
		for _, e := range all {
			if l.page(e) {
				break
			}
		}
	}
}

// page keeps an entry that falls in the requested page. It returns true when the page is full.
func (l *lister) page(e found) bool {
	if l.seen < l.skip {
		l.seen++
		return false
	}
	out := l.entry(e.p, e.d)
	if l.in.Sort == "modified" {
		out.Modified = e.mod.UTC().Format(time.RFC3339)
	}
	size := jsonSize(out) + 1
	if len(l.out) == 0 && size > l.room {
		l.tooBig = tooLarge(l.f, "a single entry")
		l.truncated = true
		return true
	}
	if len(l.out) == l.limit || size > l.room {
		l.truncated = true
		return true
	}
	l.room -= size
	l.out = append(l.out, out)
	return false
}

func (l *lister) matches(p string, d fs.DirEntry) bool {
	if l.in.Pattern != "" {
		if ok, _ := path.Match(l.in.Pattern, d.Name()); !ok {
			return false
		}
	}
	if !l.glob.Match(p) {
		return false
	}
	return len(l.in.Types) == 0 || slices.Contains(l.in.Types, typeName(d.Type()))
}

func (l *lister) entry(p string, d fs.DirEntry) entryOut {
	at := loc{root: l.start.root, dir: l.start.dir, rel: filepath.FromSlash(p)}
	e := entryOut{Path: l.f.display(at), Type: typeName(d.Type()), Protected: l.secretAt(at)}
	switch d.Type() & fs.ModeType {
	case 0:
		if info, err := d.Info(); err == nil {
			e.Size = info.Size()
		}
	case fs.ModeSymlink:
		e.Target, _ = at.root.Readlink(at.rel)
	}
	return e
}

func typeName(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "symlink"
	case m.IsDir():
		return "dir"
	case m.IsRegular():
		return "file"
	}
	return "other"
}

type metaIn struct {
	Paths         []string `json:"paths" jsonschema:"paths to check"`
	IncludeSHA256 bool     `json:"include_sha256,omitempty" jsonschema:"also return the sha256 of each regular file; default false"`
}

type metaOut struct {
	Path          string              `json:"path"`
	Exists        bool                `json:"exists"`
	Type          string              `json:"type,omitempty"`
	Size          int64               `json:"size,omitempty"`
	Mode          string              `json:"mode,omitempty"`
	Modified      string              `json:"modified,omitempty"`
	SymlinkTarget string              `json:"symlink_target,omitempty"`
	SHA256        string              `json:"sha256,omitempty"`
	Protected     bool                `json:"protected,omitempty"`
	Error         *contract.ItemError `json:"error,omitempty"`
}

func (f *server) getMetadata(ctx context.Context, c *contract.Call, in metaIn) contract.Result {
	if e := f.batchLimit(len(in.Paths), "paths"); e != nil {
		return contract.Fail("Too many paths", e)
	}
	out := make([]metaOut, len(in.Paths))
	var errs []*contract.Error
	hash := f.newHasher(ctx)
	for i, p := range in.Paths {
		m, e := f.metadataOf(reading(c), p, in.IncludeSHA256, hash)
		if e != nil {
			m = metaOut{Path: p, Error: contract.AsItem(e)}
			errs = append(errs, e.On(p))
		}
		out[i] = m
	}
	res := contract.Result{Summary: fmt.Sprintf("Checked %d paths", len(in.Paths)), Errors: errs,
		Data: map[string]any{"semantics": contract.Independent, "items": out}}
	return res
}

func (f *server) metadataOf(ac *access, p string, withSHA bool, hash *hasher) (metaOut, *contract.Error) {
	l, e := f.locateReadable(ac, p)
	if e != nil {
		return metaOut{}, e
	}
	out := metaOut{Path: f.display(l)}
	st, err := l.root.Lstat(l.rel)
	if err != nil {
		if isMissing(err) {
			return out, nil
		}
		return metaOut{}, fsError(err, p)
	}
	out.Exists = true
	out.Protected = f.isSecret(l)
	out.Type = typeName(st.Mode())
	out.Size = st.Size()
	out.Mode = fmt.Sprintf("%04o", st.Mode().Perm())
	out.Modified = st.ModTime().UTC().Format(time.RFC3339)
	if st.Mode()&fs.ModeSymlink != 0 {
		out.SymlinkTarget, _ = l.root.Readlink(l.rel)
	}
	if withSHA && st.Mode().IsRegular() && !out.Protected {
		sum, err := hash.sum(l)
		if err != nil {
			return metaOut{}, fsError(err, p)
		}
		out.SHA256 = sum
	}
	return out, nil
}
