package fsops

import (
	"context"
	"fmt"

	"github.com/is-equal/nudge/internal/contract"
)

type applyResult struct {
	Index        int           `json:"index"`
	Op           string        `json:"op"`
	Path         string        `json:"path"`
	Success      bool          `json:"success"`
	Change       string        `json:"change"`
	Note         string        `json:"note,omitempty"`
	SHA256After  string        `json:"sha256_after,omitempty"`
	ErrorCode    contract.Code `json:"error_code,omitempty"`
	ErrorMessage string        `json:"error_message,omitempty"`
}

type applyData struct {
	Semantics  contract.Semantics `json:"semantics"`
	Reversible bool               `json:"reversible"`
	BackupID   string             `json:"backup_id,omitempty"`
	RolledBack bool               `json:"rolled_back"`
	Results    []applyResult      `json:"results"`
}

func (f *server) applyChanges(ctx context.Context, c *contract.Call, in applyIn) contract.Result {
	ac := writing(c)
	plan, e := f.plan(ac, in.Changes)
	if e != nil {
		return contract.Fail("Invalid changes", e)
	}
	release, e := f.lockWrite(ctx, touchedLocs(plan))
	if e != nil {
		return contract.Fail("Nothing changed: the project is busy", e)
	}
	defer release()
	if in.StateToken != "" {
		if e := f.checkToken(plan, in.StateToken); e != nil {
			return contract.Fail("Nothing changed: the files differ from the preview", e)
		}
	}
	a := &application{f: f, ac: ac, plan: plan, mode: modeOf(in.Mode), failed: f.checkExpected(plan), operationID: c.OperationID}
	a.data = applyData{Semantics: a.mode, Reversible: true, Results: make([]applyResult, len(plan))}
	for i, p := range plan {
		a.data.Results[i] = applyResult{Index: i, Op: p.c.Op, Path: f.display(p.at), Change: "skipped"}
	}
	res := a.run(ctx)
	if a.data.BackupID != "" && !a.data.RolledBack {
		f.seal(ac, a.data.BackupID)
	}
	res.Data = a.data
	// If the full result is over the response limit, the agent still needs to know that the
	// changes ran and which backup undoes them.
	compact := make([]map[string]any, len(a.data.Results))
	for i, r := range a.data.Results {
		compact[i] = map[string]any{"index": r.Index, "success": r.Success}
		if r.ErrorCode != "" {
			compact[i]["error_code"] = r.ErrorCode
		}
	}
	res.Essentials = map[string]any{"semantics": a.data.Semantics, "backup_id": a.data.BackupID, "rolled_back": a.data.RolledBack, "results": compact}
	res.Resources = displayAll(f, touchedLocs(plan))
	res.Warnings = a.warnings
	return res
}

func (f *server) checkToken(plan []planned, want string) *contract.Error {
	got, tooLarge, e := f.stateToken(plan)
	switch {
	case e != nil:
		return e
	case tooLarge:
		return limited("a directory in these changes is too large for state_token", fmt.Sprintf("%d entries per directory under a state_token", maxTreeEntries), "", "apply without state_token, or change a smaller directory")
	case got != want:
		return contract.Errorf(contract.ConcurrentModification, "the files changed since the preview; run filesystem_preview_changes again")
	}
	return nil
}

type application struct {
	f           *server
	ac          *access
	plan        []planned
	mode        contract.Semantics
	failed      map[int]*contract.Error
	operationID string
	data        applyData
	warnings    []string
	errs        []*contract.Error
}

func (a *application) run(ctx context.Context) contract.Result {
	if a.mode == contract.AllOrNothing && len(a.failed) > 0 {
		for i := range a.plan {
			if e := a.failed[i]; e != nil {
				return a.fail(i, e, "Nothing changed")
			}
		}
	}
	m, e := a.backup()
	if e != nil {
		return contract.Fail("Nothing changed: the backup failed", e)
	}
	if m.ID != "" {
		a.data.BackupID = m.ID
	}
	r := &runner{f: a.f, w: diskWorld{}}
	done := 0
	var applied []int
	final := map[string]string{} // the last hash of each file in this call
	for i, p := range a.plan {
		e := a.failed[i]
		var out outcome
		switch {
		case e != nil:
		case ctx.Err() != nil:
			e = contract.Errorf(contract.OperationCancelled, "the call was cancelled before this change")
		default:
			out, e = r.run(p)
		}
		if e != nil {
			a.record(i, e)
			if a.mode == contract.AllOrNothing {
				return a.rollback(m, i)
			}
			continue
		}
		done++
		if out.shaAfter != "" {
			at := p.at
			if p.hasTo() {
				at = p.to
			}
			final[at.key()] = out.shaAfter
		}
		if out.change == "modified" {
			applied = append(applied, i)
		}
		a.data.Results[i].Success, a.data.Results[i].Change, a.data.Results[i].SHA256After, a.data.Results[i].Note = true, out.change, out.shaAfter, out.note
	}
	for _, i := range applied {
		// The file as the whole call left it: a later change of the same call may have moved it on,
		// and a retry of the call finds that state.
		a.f.recordApplied(appliedKey(a.plan[i]), final[a.plan[i].at.key()])
	}
	a.warnings = r.warnings
	res := contract.Result{Summary: fmt.Sprintf("%d of %d changes applied", done, len(a.plan)), Errors: a.errs}
	if a.data.BackupID != "" {
		res.Summary += "; undo with filesystem_restore_backup " + a.data.BackupID
	}
	return res
}

// dropBackup removes the backup of this call and its id from the response. It is only for a call
// whose rollback succeeded: a change that failed can still have changed the project part way (a
// recursive delete or a copy), so no other failure proves that nothing changed.
func (a *application) dropBackup(m manifest) {
	if m.ID == "" {
		return
	}
	if root, err := a.f.backups.open(false); err == nil {
		_ = root.RemoveAll(m.ID)
	}
	a.data.BackupID = ""
}

func (a *application) backup() (manifest, *contract.Error) {
	var targets []loc
	for i, p := range a.plan {
		if a.failed[i] == nil {
			targets = append(targets, p.targets()...)
		}
	}
	if len(targets) == 0 {
		return manifest{}, nil
	}
	return a.f.snapshot(targets, "before apply", a.operationID)
}

func (a *application) record(i int, e *contract.Error) {
	a.data.Results[i].Change = "failed"
	a.data.Results[i].ErrorCode, a.data.Results[i].ErrorMessage = e.Code, e.Message
	a.errs = append(a.errs, withIndex(e, i).On(a.data.Results[i].Path))
}

// fail reports a failure that stopped the whole call before any change.
func (a *application) fail(i int, e *contract.Error, summary string) contract.Result {
	a.record(i, e)
	return contract.Result{Summary: summary, Errors: a.errs}
}

// rollback puts back the state before the call, so that all_or_nothing leaves no partial change.
func (a *application) rollback(m manifest, failedAt int) contract.Result {
	for i := range a.data.Results {
		if a.data.Results[i].Success {
			a.data.Results[i].Success, a.data.Results[i].Change = false, "rolled_back"
		}
	}
	root, err := a.f.backups.open(true)
	var restoreErr *contract.Error
	if err != nil {
		restoreErr = contract.Errorf(contract.InternalError, "the backup directory cannot be opened: %v", err)
	} else if items, e := a.f.validate(a.ac, root, m, nil, false); e != nil {
		restoreErr = e
	} else {
		if _, _, errs := a.f.restoreEntries(items); len(errs) > 0 {
			restoreErr = errs[0]
		}
	}
	if restoreErr != nil {
		a.errs = append(a.errs, contract.Errorf(contract.InternalError,
			"change %d failed and the rollback failed too; restore the files with filesystem_restore_backup %s", failedAt, m.ID))
		return contract.Result{Summary: "Failed, and the rollback failed", Errors: a.errs}
	}
	a.data.RolledBack = true
	a.dropBackup(m) // the project is as it was, so the backup holds nothing that is worth keeping
	return contract.Result{Summary: fmt.Sprintf("Change %d failed; all earlier changes were rolled back", failedAt), Errors: a.errs}
}
