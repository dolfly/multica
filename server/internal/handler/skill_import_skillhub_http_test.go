package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TO (DO-376 rd_test): handler-level tests for the skillhub.cn import source.
// The developer's suite (skill_import_skillhub_test.go) exercises
// fetchFromSkillHubCn directly; these tests drive the real HTTP entry point
// ImportSkill so URL detection, upstream fetching, status mapping, and the
// database writes are covered as one path, the way `multica skill import
// --url https://skillhub.cn/skills/...` reaches it.

// skillHubHTTPImport posts a hosted-URL import request to the handler, with
// the on_conflict field the CLI always sends (multica skill import defaults
// it to "fail"), which selects the structured SkillImportResult response.
func skillHubHTTPImport(t *testing.T, url string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := newRequestAsUser(testUserID, http.MethodPost, "/api/skills/import", map[string]any{
		"url":         url,
		"on_conflict": "fail",
	})
	testHandler.ImportSkill(w, req)
	return w
}

func deleteTestSkillByName(t *testing.T, name string) {
	t.Helper()
	t.Cleanup(func() {
		var id string
		if err := testPool.QueryRow(context.Background(),
			`DELETE FROM skill WHERE workspace_id = $1 AND name = $2 RETURNING id`,
			testWorkspaceID, name).Scan(&id); err == nil {
			_, _ = testPool.Exec(context.Background(), `DELETE FROM skill_file WHERE skill_id = $1`, id)
		}
	})
}

// A slug-form skillhub.cn URL imports end to end: 201, files persisted to
// skill_file, and provenance recorded in the skill's config for refresh.
func TestImportSkill_SkillHubCnHTTPEndToEnd(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	slug := "to-http-e2e-" + strings.ToLower(strings.ReplaceAll(t.Name(), "_", "-"))
	archive := buildTestZip(t, map[string]string{
		"SKILL.md":       "---\nname: " + slug + "\ndescription: HTTP-level import.\n---\n\nBody via HTTP.\n",
		"scripts/run.sh": "#!/bin/sh\necho http\n",
	})
	newSkillHubServer(t, slug, http.StatusOK, archive, http.StatusOK)
	deleteTestSkillByName(t, slug)

	w := skillHubHTTPImport(t, "https://skillhub.cn/skills/"+slug)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}
	var body SkillImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "created" || body.Skill == nil {
		t.Fatalf("body = %#v", body)
	}
	if body.Skill.Name != slug {
		t.Errorf("name = %q, want %q", body.Skill.Name, slug)
	}
	if !strings.Contains(body.Skill.Content, "Body via HTTP.") {
		t.Errorf("content missing SKILL.md body: %q", body.Skill.Content)
	}

	// Files persisted to skill_file, not just echoed in the response.
	var scriptBody string
	if err := testPool.QueryRow(context.Background(),
		`SELECT content FROM skill_file WHERE skill_id = $1 AND path = 'scripts/run.sh'`,
		body.Skill.ID).Scan(&scriptBody); err != nil {
		t.Fatalf("scripts/run.sh not persisted: %v", err)
	}
	if scriptBody != "#!/bin/sh\necho http\n" {
		t.Errorf("scripts/run.sh = %q", scriptBody)
	}

	// Provenance in config drives refresh: type/slug/version must all be there.
	var config string
	if err := testPool.QueryRow(context.Background(),
		`SELECT config::text FROM skill WHERE id = $1`, body.Skill.ID).Scan(&config); err != nil {
		t.Fatalf("load config: %v", err)
	}
	for _, want := range []string{`"type": "skillhub_cn"`, `"slug": "` + slug + `"`, `"version": "1.7.0"`, `"source_url": "https://skillhub.cn/skills/` + slug + `"`} {
		if !strings.Contains(config, want) {
			t.Errorf("config missing %s: %s", want, config)
		}
	}
}

// An unknown slug is a user-input problem: the handler must answer 422 with a
// message that names the slug, not a generic 5xx.
func TestImportSkill_SkillHubCnUnknownSlugIs422(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	slug := "to-no-such-skill"
	newSkillHubServer(t, slug, http.StatusNotFound, nil, http.StatusNotFound)

	w := skillHubHTTPImport(t, "https://skillhub.cn/skills/"+slug)

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "skill not found on skillhub.cn") {
		t.Fatalf("body = %s, want it to name the failure", w.Body.String())
	}
}

// The bare /skills listing is not a skill: 422 at the HTTP layer with the
// correct URL forms echoed back.
func TestImportSkill_SkillHubCnListingURLIs422(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	w := skillHubHTTPImport(t, "https://skillhub.cn/skills")

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "skillhub.cn/skills/{slug}") {
		t.Fatalf("body = %s, want it to echo the expected URL format", w.Body.String())
	}
}

// A metadata response that is not JSON is an upstream failure (502), not a
// user-input error (422): the URL was fine, SkillHub answered garbage.
func TestImportSkill_SkillHubCnMalformedMetadataIs502(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	slug := "to-bad-json"
	withSkillHubFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>not json</html>"))
	})

	w := skillHubHTTPImport(t, "https://skillhub.cn/skills/"+slug)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", w.Code, w.Body.String())
	}
}
