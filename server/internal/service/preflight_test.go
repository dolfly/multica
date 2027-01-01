package service

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/dispatch"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// TestPreflightDispatchRefusesMissingField is the acceptance test for DO-908
// discipline one: a dispatch missing a required field is refused before any run
// is created, and the missing field is named. A well-formed dispatch passes.
func TestPreflightDispatchRefusesMissingField(t *testing.T) {
	validID := util.MustParseUUID("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")
	agentAssignee := pgtype.Text{String: "agent", Valid: true}
	agentID := util.MustParseUUID("11111111-2222-3333-4444-555555555555")

	wellFormed := IssueTriggerInput{Issue: db.Issue{
		ID:           validID,
		WorkspaceID:  validID,
		AssigneeType: agentAssignee,
		AssigneeID:   agentID,
	}}

	cases := []struct {
		name      string
		in        IssueTriggerInput
		wantField string
		wantCode  dispatch.ReasonCode
	}{
		{
			name: "well formed dispatch passes",
			in:   wellFormed,
		},
		{
			name: "missing workspace id is named",
			in: func() IssueTriggerInput {
				in := wellFormed
				in.Issue.WorkspaceID = pgtype.UUID{}
				return in
			}(),
			wantField: "issue.workspace_id",
			wantCode:  dispatch.ReasonPreflightFailed,
		},
		{
			name: "missing issue id is named",
			in: func() IssueTriggerInput {
				in := wellFormed
				in.Issue.ID = pgtype.UUID{}
				return in
			}(),
			wantField: "issue.id",
			wantCode:  dispatch.ReasonPreflightFailed,
		},
		{
			name: "agent target without assignee id is named",
			in: func() IssueTriggerInput {
				in := wellFormed
				in.Issue.AssigneeID = pgtype.UUID{}
				return in
			}(),
			wantField: "issue.assignee_id",
			wantCode:  dispatch.ReasonPreflightFailed,
		},
		{
			name: "assignee id without assignee type is named",
			in: func() IssueTriggerInput {
				in := wellFormed
				in.Issue.AssigneeType = pgtype.Text{}
				return in
			}(),
			wantField: "issue.assignee_type",
			wantCode:  dispatch.ReasonPreflightFailed,
		},
		{
			name: "no assignee at all is not a dispatch",
			in: func() IssueTriggerInput {
				in := wellFormed
				in.Issue.AssigneeType = pgtype.Text{}
				in.Issue.AssigneeID = pgtype.UUID{}
				return in
			}(),
		},
		{
			name: "member assignee is not a dispatch",
			in: func() IssueTriggerInput {
				in := wellFormed
				in.Issue.AssigneeType = pgtype.Text{String: "member", Valid: true}
				return in
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			field, code := PreflightDispatch(tc.in)
			if field != tc.wantField {
				t.Fatalf("field = %q, want %q", field, tc.wantField)
			}
			if code != tc.wantCode {
				t.Fatalf("code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}
