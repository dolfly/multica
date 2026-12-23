package infoflow

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// robotIdentityProbeBaseURL serves the SDK's robot-detail route so the probe can
// be exercised without a real InfoFlow tenant. The SDK builds its own client
// against this base URL; the token request is answered by the same handler.
func robotIdentityProbeBaseURL(t *testing.T, detailStatus int, detailBody string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/app_access_token":
			_, _ = w.Write([]byte(`{"code":"ok","data":{"app_access_token":"test-token","expire":3600}}`))
		case "/imRobot/detail":
			w.WriteHeader(detailStatus)
			_, _ = w.Write([]byte(detailBody))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestParseRobotIdentity(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantAgent int64
		wantUsers []string
	}{
		{
			name:      "documented agent id spelling",
			raw:       `{"agentId":77}`,
			wantAgent: 77,
		},
		{
			name:      "alternate agent id spellings",
			raw:       `{"agentid":78}`,
			wantAgent: 78,
		},
		{
			name:      "user id as a single string",
			raw:       `{"userId":"bot-77"}`,
			wantUsers: []string{"bot-77"},
		},
		{
			name:      "user id as an array",
			raw:       `{"uuapId":["bot-77","bot-78"]}`,
			wantUsers: []string{"bot-77", "bot-78"},
		},
		{
			// A generic "id" could be a row id rather than the agent id, and
			// learning a wrong id would drop messages that were addressed to us.
			name: "generic id is not accepted",
			raw:  `{"id":77}`,
		},
		{
			name: "unknown shape",
			raw:  `{"other":"x"}`,
		},
		{
			name: "empty object",
			raw:  `{}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseRobotIdentity(json.RawMessage(tc.raw))
			if tc.wantAgent == 0 && len(tc.wantUsers) == 0 {
				if got != nil {
					t.Fatalf("parseRobotIdentity(%s) = %+v, want nil", tc.raw, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("parseRobotIdentity(%s) = nil, want an identity", tc.raw)
			}
			if got.AgentID != tc.wantAgent {
				t.Errorf("AgentID = %d, want %d", got.AgentID, tc.wantAgent)
			}
			if len(got.UserIDs) != len(tc.wantUsers) {
				t.Fatalf("UserIDs = %v, want %v", got.UserIDs, tc.wantUsers)
			}
			for i := range tc.wantUsers {
				if got.UserIDs[i] != tc.wantUsers[i] {
					t.Errorf("UserIDs = %v, want %v", got.UserIDs, tc.wantUsers)
				}
			}
		})
	}
}

func TestParseRobotIdentity_UnwrapsDataEnvelope(t *testing.T) {
	got := parseRobotIdentity(json.RawMessage(`{"code":"ok","data":{"agentId":77,"userId":"bot-77"}}`))
	if got == nil || got.AgentID != 77 || len(got.UserIDs) != 1 {
		t.Fatalf("parseRobotIdentity() = %+v, want agent 77 / bot-77", got)
	}
}

func TestParseRobotIdentity_UnwrapsNestedDataEnvelope(t *testing.T) {
	// The live /imRobot/detail route nests the identity two `data` envelopes
	// deep; the one-level parser never saw it, so the two production
	// installations were persisted without a robot identity.
	raw := `{"code":"ok","data":{"message":"success","data":{"agentId":56936,"imId":4100155845,"name":"DO","userId":"u-56936"}}}`
	got := parseRobotIdentity(json.RawMessage(raw))
	if got == nil {
		t.Fatal("parseRobotIdentity() = nil, want the nested identity")
	}
	if got.AgentID != 56936 {
		t.Errorf("AgentID = %d, want 56936", got.AgentID)
	}
	if got.ImID != 4100155845 {
		t.Errorf("ImID = %d, want 4100155845", got.ImID)
	}
	if len(got.UserIDs) != 1 || got.UserIDs[0] != "u-56936" {
		t.Errorf("UserIDs = %v, want [u-56936]", got.UserIDs)
	}
}

func TestParseRobotIdentity_AgentOnlyNestedEnvelope(t *testing.T) {
	// The second production robot (见著, agentId=43120) has no user id key.
	raw := `{"code":"ok","data":{"data":{"agentId":43120,"imId":4100139586,"robotName":"见著"}}}`
	got := parseRobotIdentity(json.RawMessage(raw))
	if got == nil || got.AgentID != 43120 {
		t.Fatalf("parseRobotIdentity() = %+v, want agent 43120", got)
	}
	if got.ImID != 4100139586 {
		t.Errorf("ImID = %d, want 4100139586", got.ImID)
	}
	if len(got.UserIDs) != 0 {
		t.Errorf("UserIDs = %v, want empty", got.UserIDs)
	}
}

func TestProbeRobotIdentity_Success(t *testing.T) {
	base := robotIdentityProbeBaseURL(t, http.StatusOK, `{"code":"ok","data":{"agentId":77,"userId":"bot-77"}}`)
	got := probeRobotIdentity(context.Background(), "appkey", "secret", base)
	if got == nil {
		t.Fatal("probeRobotIdentity() = nil, want the served identity")
	}
	if got.AgentID != 77 || len(got.UserIDs) != 1 || got.UserIDs[0] != "bot-77" {
		t.Errorf("probeRobotIdentity() = %+v", got)
	}
}

func TestProbeRobotIdentity_NestedEnvelope(t *testing.T) {
	// The real route nests the identity two data envelopes deep.
	base := robotIdentityProbeBaseURL(t, http.StatusOK, `{"code":"ok","data":{"message":"success","data":{"agentId":56936,"name":"DO"}}}`)
	got := probeRobotIdentity(context.Background(), "appkey", "secret", base)
	if got == nil || got.AgentID != 56936 {
		t.Fatalf("probeRobotIdentity() = %+v, want agent 56936", got)
	}
}

func TestProbeRobotIdentity_FailuresStayPermissive(t *testing.T) {
	// A platform that does not expose the detail route must not block an install.
	base := robotIdentityProbeBaseURL(t, http.StatusInternalServerError, `{"code":"error"}`)
	if got := probeRobotIdentity(context.Background(), "appkey", "secret", base); got != nil {
		t.Errorf("probeRobotIdentity() = %+v, want nil on an error response", got)
	}
	// An answer without a usable identity is "unknown", never a guess.
	base = robotIdentityProbeBaseURL(t, http.StatusOK, `{"code":"ok","data":{"other":"x"}}`)
	if got := probeRobotIdentity(context.Background(), "appkey", "secret", base); got != nil {
		t.Errorf("probeRobotIdentity() = %+v, want nil for an unusable identity", got)
	}
}

func TestRobotIdentityFromConfig(t *testing.T) {
	raw := mustJSON(t, installConfig{
		AppID:              "appkey-B",
		AppSecretEncrypted: base64.StdEncoding.EncodeToString([]byte("sealed")),
		Robot:              &robotIdentity{AgentID: 77, UserIDs: []string{"bot-77"}},
	})
	got := robotIdentityFromConfig(raw)
	if got.AgentID != 77 || len(got.UserIDs) != 1 {
		t.Errorf("robotIdentityFromConfig() = %+v", got)
	}
	for _, legacy := range [][]byte{nil, []byte("{not json"), mustJSON(t, installConfig{AppID: "a"})} {
		if got := robotIdentityFromConfig(legacy); got.AgentID != 0 || len(got.UserIDs) != 0 {
			t.Errorf("robotIdentityFromConfig(%s) = %+v, want zero", legacy, got)
		}
	}
}
