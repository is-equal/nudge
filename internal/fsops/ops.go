package fsops

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"

	"github.com/is-equal/nudge/internal/contract"
)

// change is one operation of a batch. Only the fields of its op may be set.
type change struct {
	Op             string  `json:"op" jsonschema:"operation: write, edit, append, patch, mkdir, move, copy or delete"`
	Path           string  `json:"path" jsonschema:"file or directory the operation acts on"`
	Content        *string `json:"content,omitempty" jsonschema:"write: the whole new content of the file; append: the text to add at the end"`
	MustNotExist   bool    `json:"must_not_exist,omitempty" jsonschema:"write: create a new file only; fail if the file already exists"`
	ExpectedSHA256 string  `json:"expected_sha256,omitempty" jsonschema:"sha256 of the file as you read it; the change fails if the file differs. Required for a write onto a file that exists; an edit, a patch and an append work without it"`
	Edits          []edit  `json:"edits,omitempty" jsonschema:"edit: replacements applied in order"`
	Patch          string  `json:"patch,omitempty" jsonschema:"patch: unified diff for this one file; the file headers are ignored"`
	To             string  `json:"to,omitempty" jsonschema:"move, copy: the destination path"`
	Overwrite      bool    `json:"overwrite,omitempty" jsonschema:"move, copy: replace the destination if it exists"`
	Recursive      bool    `json:"recursive,omitempty" jsonschema:"copy: copy a directory with its content; delete: delete a directory with its content"`
}

type edit struct {
	OldText    string `json:"old_text" jsonschema:"text to replace; it must occur exactly once unless replace_all is true"`
	NewText    string `json:"new_text" jsonschema:"replacement text; an empty string removes old_text"`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"replace every occurrence"`
}

var opFields = map[string][]string{
	"write":  {"content", "must_not_exist", "expected_sha256"},
	"edit":   {"edits", "expected_sha256"},
	"append": {"content", "expected_sha256"},
	"patch":  {"patch", "expected_sha256"},
	"mkdir":  {},
	"move":   {"to", "overwrite"},
	"copy":   {"to", "overwrite", "recursive"},
	"delete": {"recursive"},
}

func (c change) provided() []string {
	var names []string
	add := func(name string, set bool) {
		if set {
			names = append(names, name)
		}
	}
	add("content", c.Content != nil)
	add("must_not_exist", c.MustNotExist)
	add("expected_sha256", c.ExpectedSHA256 != "")
	add("edits", len(c.Edits) > 0)
	add("patch", c.Patch != "")
	add("to", c.To != "")
	add("overwrite", c.Overwrite)
	add("recursive", c.Recursive)
	return names
}

// planned is a validated change with its paths resolved.
type planned struct {
	index int
	c     change
	at    loc
	to    loc
}

// actsOnTrees is true when the change may move, copy or delete a whole directory, so its state
// token must cover the content of directories and not only their existence.
func (p planned) actsOnTrees() bool {
	return p.c.Op == "move" || p.c.Op == "copy" || (p.c.Op == "delete" && p.c.Recursive)
}

func (p planned) hasTo() bool { return p.c.To != "" }

// targets are the paths the change may modify, for the backup.
func (p planned) targets() []loc {
	switch p.c.Op {
	case "move":
		return []loc{p.at, p.to}
	case "copy":
		return []loc{p.to}
	}
	return []loc{p.at}
}

// touched are the paths whose state the state token covers.
func (p planned) touched() []loc {
	if p.hasTo() {
		return []loc{p.at, p.to}
	}
	return []loc{p.at}
}

// plan checks every change before anything runs: its op, its fields, its paths and its limits.
func (f *server) plan(ac *access, changes []change) ([]planned, *contract.Error) {
	if e := f.batchLimit(len(changes), "changes"); e != nil {
		return nil, e
	}
	plan := make([]planned, len(changes))
	for i, c := range changes {
		p, e := f.planOne(ac, i, c)
		if e != nil {
			return nil, withIndex(e, i)
		}
		plan[i] = p
	}
	return plan, nil
}

func (f *server) planOne(ac *access, i int, c change) (planned, *contract.Error) {
	allowed, ok := opFields[c.Op]
	if !ok {
		return planned{}, contract.Errorf(contract.InvalidArgument, "unknown op %q", c.Op)
	}
	for _, name := range c.provided() {
		if !slices.Contains(allowed, name) {
			return planned{}, contract.Errorf(contract.InvalidArgument, "field %q is not allowed for op %q; allowed: %v", name, c.Op, allowed)
		}
	}
	if e := f.requireFields(c); e != nil {
		return planned{}, e
	}
	p := planned{index: i, c: c}
	var e *contract.Error
	if p.at, e = f.locate(ac, c.Path); e != nil {
		return planned{}, e
	}
	if p.hasTo() {
		if p.to, e = f.locate(ac, c.To); e != nil {
			return planned{}, e
		}
	}
	return p, nil
}

func (f *server) requireFields(c change) *contract.Error {
	missing := func(name string) *contract.Error {
		return contract.Errorf(contract.InvalidArgument, "op %q needs the field %q", c.Op, name)
	}
	switch {
	case c.Path == "":
		return missing("path")
	case (c.Op == "write" || c.Op == "append") && c.Content == nil:
		return missing("content")
	case c.Op == "append" && *c.Content == "":
		return contract.Errorf(contract.InvalidArgument, "the content to append is empty")
	case c.Content != nil && int64(len(*c.Content)) > f.opts.MaxFileBytes:
		return limited(fmt.Sprintf("content has %d bytes", len(*c.Content)), f.fileLimit(), "--max-file-bytes", "write less in one change, or split the content over several files")
	case c.Op == "edit" && len(c.Edits) == 0:
		return missing("edits")
	case c.Op == "edit" && f.longestNewText(c) > f.opts.MaxFileBytes:
		return limited("an edit has a new_text over the file size limit", f.fileLimit(), "--max-file-bytes", "replace with a shorter new_text, or split the edit")
	case c.Op == "patch" && c.Patch == "":
		return missing("patch")
	case c.Op == "patch" && int64(len(c.Patch)) > f.opts.MaxFileBytes:
		return limited(fmt.Sprintf("patch has %d bytes", len(c.Patch)), f.fileLimit(), "--max-file-bytes", "split the patch into several patch changes with fewer hunks")
	case (c.Op == "move" || c.Op == "copy") && c.To == "":
		return missing("to")
	}
	return nil
}

func (f *server) longestNewText(c change) int64 {
	var longest int64
	for _, e := range c.Edits {
		longest = max(longest, int64(len(e.NewText)))
	}
	return longest
}

// stateToken fingerprints the current state of every path the plan touches. It changes when any
// of them changes, so the apply of a reviewed preview can tell that the disk moved on. tooLarge is
// true when a directory holds more entries than the token can cover.
func (f *server) stateToken(plan []planned) (token string, tooLarge bool, e *contract.Error) {
	seen := map[string]string{}
	for _, p := range plan {
		for _, l := range p.touched() {
			state, e := f.stateOf(l, p.actsOnTrees())
			if e != nil {
				return "", false, e
			}
			seen[f.display(l)] = state
			tooLarge = tooLarge || state == treeTooLarge
		}
	}
	lines := make([]string, 0, len(seen))
	for path, state := range seen {
		lines = append(lines, path+"\x00"+state)
	}
	sort.Strings(lines)
	var all []byte
	for _, line := range lines {
		all = append(all, line...)
		all = append(all, '\n')
	}
	return sha(all), tooLarge, nil
}

const (
	maxTreeEntries = 1000
	treeTooLarge   = "dir:too-large"
)

func (f *server) stateOf(l loc, tree bool) (string, *contract.Error) {
	st, err := l.root.Lstat(l.rel)
	switch {
	case err != nil && isMissing(err):
		return "absent", nil
	case err != nil:
		return "", fsError(err, f.display(l))
	case st.IsDir() && tree:
		return f.treeState(l)
	case st.IsDir():
		return "dir", nil
	case !st.Mode().IsRegular():
		return "other", nil
	}
	sum, err := hashFile(l)
	if err != nil {
		return "", fsError(err, f.display(l))
	}
	return sum, nil
}

// treeState fingerprints a directory by the path, type, size and modification time of its entries.
func (f *server) treeState(l loc) (string, *contract.Error) {
	var lines []string
	err := fs.WalkDir(l.root.FS(), l.fsPath(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if len(lines) >= maxTreeEntries {
			return errTreeTooLarge
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("%s %v %d %d", p, fi.Mode().Type(), fi.Size(), fi.ModTime().UnixNano()))
		return nil
	})
	switch {
	case errors.Is(err, errTreeTooLarge):
		return treeTooLarge, nil
	case err != nil:
		return "", fsError(err, f.display(l))
	}
	return "dir:" + sha([]byte(strings.Join(lines, "\n"))), nil
}

var errTreeTooLarge = errors.New("too many entries")

// checkExpected checks the proof that each change brings, before any change runs: the hash of the
// file that the agent read. The result maps the index of each failing change to its error.
func (f *server) checkExpected(plan []planned) map[int]*contract.Error {
	failed := map[int]*contract.Error{}
	for _, p := range plan {
		if e := f.guardPaths(p); e != nil {
			failed[p.index] = e
		} else if e := f.checkProof(p); e != nil {
			failed[p.index] = e
		}
	}
	return failed
}

func (f *server) checkProof(p planned) *contract.Error {
	if p.c.ExpectedSHA256 == "" {
		return f.requireProofToOverwrite(p)
	}
	state, e := f.stateOf(p.at, false)
	switch {
	case e != nil:
		return e
	case state == "absent":
		return contract.Errorf(contract.ResourceNotFound, "expected_sha256 was given but the file does not exist").On(f.display(p.at))
	case state == p.c.ExpectedSHA256, f.alreadyWritten(p), f.wasApplied(p, state):
		return nil
	}
	advice := "read it again and redo the change"
	if p.c.Op == "edit" || p.c.Op == "append" {
		advice += fmt.Sprintf(", or send this %s without expected_sha256, which it does not need", p.c.Op)
	}
	return contract.Errorf(contract.ConcurrentModification,
		"the file changed since you read it (expected sha256 %.12s, found %.12s); %s", p.c.ExpectedSHA256, state, advice).On(f.display(p.at))
}

// requireProofToOverwrite refuses a write onto a file that exists when the agent did not give the
// hash it read, because the write would replace content that the agent never saw. An edit or a
// patch needs no hash, since its old text proves what the agent saw, and an append replaces nothing.
func (f *server) requireProofToOverwrite(p planned) *contract.Error {
	if p.c.Op != "write" || p.c.MustNotExist {
		return nil
	}
	state, e := f.stateOf(p.at, false)
	switch {
	case e != nil:
		return e
	case state == "absent", state == "dir", state == "other", state == sha([]byte(*p.c.Content)):
		return nil
	}
	return contract.Errorf(contract.InvalidArgument,
		"the file exists and this write has no expected_sha256, so it would replace content you have not read; read the file with filesystem_read_files and pass its sha256 as expected_sha256, or set must_not_exist to create a new file only").On(f.display(p.at))
}
