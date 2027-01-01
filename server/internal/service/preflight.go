package service

import "github.com/multica-ai/multica/server/internal/dispatch"

// PreflightDispatch is the structural, side-effect-free validation a dispatch
// must pass before a run is created (DO-908, borrowing Symphony §5's
// "validate before dispatch": refuse a request that is missing a field rather
// than let it detonate inside the run).
//
// It checks only the REQUIRED FIELDS of the dispatch request — the shape of the
// issue write that could start a run — and returns the first missing/invalid
// field's name together with a stable reason code. It does no I/O and consults
// no state, so its result is deterministic and assertable in tests. Semantic
// admission (permissions, runtime readiness, parking) stays in WillEnqueueRun;
// this gate is the narrower "could this request ever be well-formed enough to
// produce a run" check.
//
// Returns ("", "") when the dispatch is structurally complete. A non-empty
// field is the precise cause and is intended for the restricted server log
// only (see handler/admission.go): the wire carries just the reason code.
func PreflightDispatch(in IssueTriggerInput) (field string, code dispatch.ReasonCode) {
	issue := in.Issue

	// A dispatch is always scoped to a concrete workspace and a concrete
	// issue. Without them the rest of admission has nothing to key on.
	if !issue.WorkspaceID.Valid {
		return "issue.workspace_id", dispatch.ReasonPreflightFailed
	}
	// A brand-new issue has no ID yet: the row does not exist until the write
	// lands, and the create preview path (MUL-3375) builds a synthetic db.Issue
	// with ID unset. Only for creates is a missing ID a legal shape; any other
	// write must already be bound to an existing issue row.
	if !in.IsCreate && !issue.ID.Valid {
		return "issue.id", dispatch.ReasonPreflightFailed
	}

	// A dispatch needs an execution target. The two halves of the target must
	// agree: an agent/squad type with no id (or an id with no type) is a
	// malformed request, not "no run expected" — refusing it here and naming
	// the field is the whole point of the preflight. A half-specified target
	// would otherwise fall through as a silent no-op.
	typeSet := issue.AssigneeType.Valid
	idSet := issue.AssigneeID.Valid
	if !typeSet && !idSet {
		// No target at all: not a malformed dispatch, just no run to start.
		return "", ""
	}
	if typeSet && issue.AssigneeType.String != "agent" && issue.AssigneeType.String != "squad" {
		// A non-executing assignee (member/user). Not a dispatch.
		return "", ""
	}
	if !typeSet {
		return "issue.assignee_type", dispatch.ReasonPreflightFailed
	}
	if !idSet {
		return "issue.assignee_id", dispatch.ReasonPreflightFailed
	}
	return "", ""
}
