package handler

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/connectedapps"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// OpenConnector connections (DO-762) fold into the same team / personal
// account lists as Composio, so "who is using" an app and disconnecting it
// work identically across channels.

func connectionFromOpenConnector(row db.OpenconnectorConnection) AppConnectionResponse {
	conn := AppConnectionResponse{
		ID:          uuidToString(row.ID),
		ToolkitSlug: row.Service,
		Status:      row.Status,
		ConnectedAt: timestampToString(row.ConnectedAt),
		LastUsedAt:  timestampToPtr(row.LastUsedAt),
	}
	if !row.OwnerUserID.Valid {
		conn.ConnectedBy = uuidToPtr(row.ConnectedBy)
	}
	return conn
}

// openConnectorConnections lists a workspace's OpenConnector team accounts, or
// a member's personal accounts, or none when the channel is off.
func (h *Handler) openConnectorConnections(r *http.Request, scope string, workspaceID, owner pgtype.UUID) ([]db.OpenconnectorConnection, error) {
	if h.OpenConnector == nil {
		return nil, nil
	}
	ctx := r.Context()
	if scope == connectedapps.ScopeTeam {
		return h.Queries.ListOpenConnectorTeamConnections(ctx, workspaceID)
	}
	return h.Queries.ListOpenConnectorPersonalConnections(ctx, db.ListOpenConnectorPersonalConnectionsParams{WorkspaceID: workspaceID, OwnerUserID: owner})
}
