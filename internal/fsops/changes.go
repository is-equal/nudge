package fsops

import (
	"context"
	"fmt"

	"github.com/is-equal/nudge/internal/contract"
	"github.com/is-equal/nudge/internal/textdiff"
)

type previewIn struct {
	Changes []change `json:"changes" jsonschema:"the changes to check, in the order they would run"`
	Mode    string   `json:"mode,omitempty" jsonschema:"all_or_nothing (default) or independent"`
	Detail  string   `json:"detail,omitempty" jsonschema:"summary, files (default) or diff"`
}

type applyIn struct {
	Changes    []change `json:"changes" jsonschema:"the changes to make, in order"`
	Mode       string   `json:"mode,omitempty" jsonschema:"all_or_nothing (default): if one change fails, all are undone; independent: every change runs on its own"`
	StateToken string   `json:"state_token,omitempty" jsonschema:"state_token from filesystem_preview_changes; the call fails if the files changed since the preview"`
}

const changeHelp = "Each change is an object with op and path, plus only the fields of its op. " +
	"write: content, must_not_exist, expected_sha256. edit: edits (old_text, new_text, replace_all) and expected_sha256. " +
	"append: content, added at the end of a file that exists, on a line of its own; use it instead of >>. " +
	"patch: a unified diff for one file, and expected_sha256. mkdir: nothing more. move: to, overwrite. copy: to, overwrite, recursive. delete: recursive. " +
	"expected_sha256 is the sha256 that filesystem_read_files gave for the file. " +
	"A write onto a file that exists needs expected_sha256 (read the file first), or must_not_exist to create only a new file; a write that creates a new file needs none. " +
	"edit, append and patch need no hash: an edit without it still works after someone else changed another part of the file. " +
	"With a hash, a file that changed since you read it fails with CONCURRENT_MODIFICATION. " +
	"A change whose result is already in the file, for example when you retry after a lost response, is reported as unchanged with a note and is not an error."

func (f *server) addChangeTools() {
	rules := []contract.Rule{
		contract.At("changes", contract.MinItems(1)),
		contract.At("changes.[].op", contract.Enum("write", "edit", "append", "patch", "mkdir", "move", "copy", "delete")),
		contract.At("changes.[].path", contract.Length(1, 4096)),
		contract.At("changes.[].to", contract.Length(1, 4096)),
		contract.At("changes.[].expected_sha256", contract.Pattern(`^[a-f0-9]{64}$`)),
		contract.At("changes.[].edits", contract.Items(1, 50)),
		contract.At("changes.[].edits.[].old_text", contract.Length(1, int(f.opts.MaxFileBytes))),
		contract.At("mode", contract.Enum("all_or_nothing", "independent")),
	}
	preview := append([]contract.Rule{contract.At("detail", contract.Enum("summary", "files", "diff"))}, rules...)
	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_preview_changes",
		Title: "Preview changes",
		Description: "Check a list of file changes and show what they would do, without changing anything. Use it before filesystem_apply_changes for edits, patches, moves or deletes. " +
			changeHelp + "\n\nIt returns, for each change, the effect, the hashes before and after, conflicts that would make it fail, and risks such as overwriting a file. " +
			"With detail diff it adds a unified diff of each text change. It also returns a state_token: pass it to filesystem_apply_changes so the apply fails if the files changed in between.",
		Effect:     contract.ReadOnly,
		Idempotent: true,
	}, contract.Schema[previewIn](preview...), f.previewChanges)

	contract.Add(f.s, contract.Tool{
		Name:  "filesystem_apply_changes",
		Title: "Apply changes",
		Description: "Change the project's files: write, edit, append, patch, create directories, move, copy and delete; use it instead of sed -i, shell redirection or your agent tool's own edit tools. " + changeHelp +
			"\n\nBefore the first change it saves a backup of every path it may touch and returns backup_id; filesystem_restore_backup undoes the call. " +
			"With mode all_or_nothing (default), a failed change rolls back the earlier ones. With independent, every change runs and each has its own result. " +
			"An edit needs old_text to occur exactly once. For the same change in many files, use filesystem_replace. Deleting a directory with its content is refused unless the person started the server with that permission.",
		Effect: contract.Destructive,
	}, contract.Schema[applyIn](rules...), f.applyChanges)
}

type conflict struct {
	Code    contract.Code `json:"code"`
	Message string        `json:"message"`
}

type previewOp struct {
	Index         int        `json:"index"`
	Op            string     `json:"op"`
	Path          string     `json:"path"`
	Change        string     `json:"change"`
	SHA256Before  string     `json:"sha256_before,omitempty"`
	SHA256After   string     `json:"sha256_after,omitempty"`
	Conflicts     []conflict `json:"conflicts"`
	Risks         []string   `json:"risks,omitempty"`
	Note          string     `json:"note,omitempty"`
	Diff          string     `json:"diff,omitempty"`
	DiffTruncated bool       `json:"diff_truncated,omitempty"`
}

func (f *server) previewChanges(ctx context.Context, c *contract.Call, in previewIn) contract.Result {
	plan, e := f.plan(reading(c), in.Changes)
	if e != nil {
		return contract.Fail("Invalid changes", e)
	}
	token, tooLarge, e := f.stateToken(plan)
	if e != nil {
		return contract.Fail("Cannot check the files", e)
	}
	detail := in.Detail
	if detail == "" {
		detail = "files"
	}
	mismatched := f.checkExpected(plan)
	r := &runner{f: f, w: newMemWorld()}
	budget := f.responseBudget()/2 - envelopeReserve
	ops := make([]previewOp, len(plan))
	failing := 0
	for i, p := range plan {
		op := previewOp{Index: i, Op: p.c.Op, Path: f.display(p.at), Change: "none", Conflicts: []conflict{}}
		out, err := outcome{}, mismatched[i]
		if err == nil {
			out, err = r.run(p)
		}
		if err != nil {
			op.Conflicts = append(op.Conflicts, conflict{err.Code, err.Message})
			failing++
		} else {
			op.Change, op.SHA256Before, op.SHA256After, op.Risks, op.Note = out.change, out.shaBefore, out.shaAfter, out.risks, out.note
			if detail == "diff" && out.isText {
				op.Diff, op.DiffTruncated = fitDiff(op.Path, out, &budget)
			}
		}
		if detail == "summary" {
			op.SHA256Before, op.SHA256After, op.Risks = "", "", nil
		}
		ops[i] = op
	}
	data := map[string]any{"semantics": modeOf(in.Mode), "state_token": token, "would_succeed": failing == 0, "changes": ops}
	res := contract.OK(fmt.Sprintf("%d of %d changes would succeed", len(plan)-failing, len(plan)), data)
	res.Warnings = r.warnings
	if tooLarge {
		res.Warnings = append(res.Warnings, "a directory holds too many entries for state_token; filesystem_apply_changes refuses a state_token for this change")
	}
	res.Resources = displayAll(f, touchedLocs(plan))
	return res
}

func fitDiff(path string, out outcome, budget *int) (string, bool) {
	diff := string(textdiff.Diff("a/"+path, out.before, "b/"+path, out.after))
	text, cut := fitLines(diff, max(*budget, 0))
	*budget -= jsonLen(text)
	if cut {
		*budget = 0
	}
	return text, cut
}

func modeOf(m string) contract.Semantics {
	if m == "independent" {
		return contract.Independent
	}
	return contract.AllOrNothing
}

func touchedLocs(plan []planned) []loc {
	var locs []loc
	for _, p := range plan {
		locs = append(locs, p.touched()...)
	}
	return locs
}
