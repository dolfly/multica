package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// withSkillHubFixture points skillHubAPIBase at an httptest server and restores
// it on cleanup.
func withSkillHubFixture(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	prev := skillHubAPIBase
	skillHubAPIBase = srv.URL + "/api/v1"
	t.Cleanup(func() { skillHubAPIBase = prev; srv.Close() })
}

// skillHubFixture records the query each endpoint received.
type skillHubFixture struct {
	metaQuery     map[string]string
	downloadQuery map[string]string
}

func TestDetectImportSource_SkillHubCn(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want importSource
	}{
		{"https", "https://skillhub.cn/skills/find-skills", sourceSkillHubCn},
		{"www", "https://www.skillhub.cn/skills/find-skills", sourceSkillHubCn},
		{"scheme-less", "skillhub.cn/skills/find-skills", sourceSkillHubCn},
		{"namespace form", "https://skillhub.cn/skills/ndcccccc/calendar", sourceSkillHubCn},
		{"listing page still detects the host", "https://skillhub.cn/skills", sourceSkillHubCn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, normalized, err := detectImportSource(tc.url)
			if err != nil {
				t.Fatalf("detectImportSource(%q): %v", tc.url, err)
			}
			if got != tc.want {
				t.Fatalf("source = %v, want %v", got, tc.want)
			}
			if !strings.HasPrefix(normalized, "https://") {
				t.Fatalf("normalized = %q, want an https URL", normalized)
			}
		})
	}
}

// An unsupported host must name skillhub.cn among the supported sources, so a
// user who pasted a SkillHub link with a typo can see what is accepted.
func TestDetectImportSource_UnsupportedHostListsSkillHub(t *testing.T) {
	_, _, err := detectImportSource("https://example.com/skills/foo")
	if err == nil {
		t.Fatal("expected an unsupported-source error")
	}
	if !strings.Contains(err.Error(), "skillhub.cn") {
		t.Fatalf("error = %q, want it to list skillhub.cn", err.Error())
	}
}

func TestParseSkillHubParts(t *testing.T) {
	cases := []struct {
		name          string
		url           string
		wantNamespace string
		wantSlug      string
		wantErr       bool
	}{
		{"slug only", "https://skillhub.cn/skills/find-skills", "", "find-skills", false},
		{"namespace and slug", "https://skillhub.cn/skills/ndcccccc/calendar", "ndcccccc", "calendar", false},
		{"at-prefixed namespace", "https://skillhub.cn/skills/@ndcccccc/calendar", "ndcccccc", "calendar", false},
		{"trailing slash", "https://skillhub.cn/skills/find-skills/", "", "find-skills", false},
		{"listing page", "https://skillhub.cn/skills", "", "", true},
		{"root", "https://skillhub.cn/", "", "", true},
		{"too many segments", "https://skillhub.cn/skills/a/b/c", "", "", true},
		{"empty segments", "https://skillhub.cn/skills//", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			namespace, slug, err := parseSkillHubParts(tc.url)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got namespace=%q slug=%q", namespace, slug)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSkillHubParts: %v", err)
			}
			if namespace != tc.wantNamespace || slug != tc.wantSlug {
				t.Fatalf("got (%q, %q), want (%q, %q)", namespace, slug, tc.wantNamespace, tc.wantSlug)
			}
		})
	}
}

// newSkillHubServer serves the metadata + archive pair for one slug and records
// the query each endpoint received.
func newSkillHubServer(t *testing.T, slug string, metaStatus int, archive []byte, archiveStatus int) *skillHubFixture {
	t.Helper()
	f := &skillHubFixture{}
	withSkillHubFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/skills/"+slug:
			f.metaQuery = queryMap(r)
			if metaStatus != http.StatusOK {
				w.WriteHeader(metaStatus)
				return
			}
			writeJSON(w, http.StatusOK, skillHubSkillResponse{
				Skill:         skillHubSkill{Summary: "Discovers skills from a scenario."},
				LatestVersion: skillHubVersion{Version: "1.7.0"},
				Namespace:     skillHubNamespace{Handle: "ndcccccc"},
			})
		case r.URL.Path == "/api/v1/download":
			f.downloadQuery = queryMap(r)
			if archiveStatus != http.StatusOK {
				w.WriteHeader(archiveStatus)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	})
	return f
}

func queryMap(r *http.Request) map[string]string {
	out := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

func TestFetchFromSkillHubCn_ImportsBundle(t *testing.T) {
	archive := buildTestZip(t, map[string]string{
		"SKILL.md":          "---\nname: find-skills\ndescription: Scenario-driven skill finder.\n---\n\nBody text.\n",
		"scripts/run.sh":    "#!/bin/sh\necho hi\n",
		"docs/readme.md":    "# Readme\n",
		"assets/notes.txt":  "plain text asset\n",
		"__MACOSX/ignored.": "noise",
	})
	newSkillHubServer(t, "find-skills", http.StatusOK, archive, http.StatusOK)

	client := &http.Client{}
	imported, err := fetchFromSkillHubCn(context.Background(), client, "https://skillhub.cn/skills/find-skills")
	if err != nil {
		t.Fatalf("fetchFromSkillHubCn: %v", err)
	}

	if imported.name != "find-skills" {
		t.Fatalf("name = %q, want find-skills", imported.name)
	}
	if imported.description != "Scenario-driven skill finder." {
		t.Fatalf("description = %q", imported.description)
	}
	if !strings.Contains(imported.content, "Body text.") {
		t.Fatalf("content = %q, want the SKILL.md body", imported.content)
	}

	want := []string{"assets/notes.txt", "docs/readme.md", "scripts/run.sh"}
	got := filePaths(imported)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files = %v, want %v", got, want)
	}
	if body, ok := fileContent(imported, "scripts/run.sh"); !ok || body != "#!/bin/sh\necho hi\n" {
		t.Fatalf("scripts/run.sh = %q (ok=%v)", body, ok)
	}

	if imported.origin["type"] != "skillhub_cn" {
		t.Fatalf("origin.type = %v, want skillhub_cn", imported.origin["type"])
	}
	if imported.origin["slug"] != "find-skills" {
		t.Fatalf("origin.slug = %v", imported.origin["slug"])
	}
	if imported.origin["version"] != "1.7.0" {
		t.Fatalf("origin.version = %v, want 1.7.0", imported.origin["version"])
	}
	if imported.origin["source_url"] != "https://skillhub.cn/skills/find-skills" {
		t.Fatalf("origin.source_url = %v", imported.origin["source_url"])
	}
	if _, ok := imported.origin["namespace"]; ok {
		t.Fatalf("origin.namespace = %v, want it absent for a slug-only URL", imported.origin["namespace"])
	}
}

// A namespace-qualified URL must forward the namespace to both endpoints, so a
// slug that is only unique within its publisher resolves to the right skill.
func TestFetchFromSkillHubCn_ForwardsNamespace(t *testing.T) {
	archive := buildTestZip(t, map[string]string{
		"SKILL.md": "---\nname: calendar\n---\n\nCalendar body.\n",
	})
	fixture := newSkillHubServer(t, "calendar", http.StatusOK, archive, http.StatusOK)

	client := &http.Client{}
	imported, err := fetchFromSkillHubCn(context.Background(), client, "https://skillhub.cn/skills/ndcccccc/calendar")
	if err != nil {
		t.Fatalf("fetchFromSkillHubCn: %v", err)
	}

	if got := fixture.metaQuery["namespace"]; got != "ndcccccc" {
		t.Fatalf("metadata namespace = %q, want ndcccccc", got)
	}
	if got := fixture.downloadQuery["namespace"]; got != "ndcccccc" {
		t.Fatalf("download namespace = %q, want ndcccccc", got)
	}
	if got := fixture.downloadQuery["slug"]; got != "calendar" {
		t.Fatalf("download slug = %q, want calendar", got)
	}
	if imported.origin["namespace"] != "ndcccccc" {
		t.Fatalf("origin.namespace = %v, want ndcccccc", imported.origin["namespace"])
	}
}

// The archive reader is shared with the upload path, so whatever it keeps for a
// binary asset the SkillHub import must keep too — no second, lossier parser.
func TestFetchFromSkillHubCn_MatchesArchiveParser(t *testing.T) {
	archive := buildTestZip(t, map[string]string{
		"SKILL.md":     "---\nname: mixed\n---\n\nMixed bundle.\n",
		"assets/a.txt": "text asset\n",
		"assets/b.bin": "\x00\x01\x02binary\xff",
	})
	newSkillHubServer(t, "mixed", http.StatusOK, archive, http.StatusOK)

	client := &http.Client{}
	imported, err := fetchFromSkillHubCn(context.Background(), client, "https://skillhub.cn/skills/mixed")
	if err != nil {
		t.Fatalf("fetchFromSkillHubCn: %v", err)
	}
	direct, err := parseSkillArchive(archive, "mixed.zip")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}

	if strings.Join(filePaths(imported), ",") != strings.Join(filePaths(direct), ",") {
		t.Fatalf("files = %v, want the archive parser's %v", filePaths(imported), filePaths(direct))
	}
	if imported.content != direct.content {
		t.Fatalf("content = %q, want %q", imported.content, direct.content)
	}
}

func TestFetchFromSkillHubCn_UnknownSlugIsAnInputError(t *testing.T) {
	newSkillHubServer(t, "gone", http.StatusNotFound, nil, http.StatusOK)

	_, err := fetchFromSkillHubCn(context.Background(), &http.Client{}, "https://skillhub.cn/skills/gone")
	if err == nil {
		t.Fatal("expected an error for an unknown slug")
	}
	if !isImportInputError(err) {
		t.Fatalf("error = %q, want a wrapped input error", err.Error())
	}
	if !strings.Contains(err.Error(), "not found on skillhub.cn") {
		t.Fatalf("error = %q, want a not-found message", err.Error())
	}
	if status, _ := importSkillErrorResponse(context.Background(), err); status != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", status)
	}
}

// A 404 on the download endpoint (metadata exists, archive is gone) is reported
// as a missing skill rather than an opaque upstream failure.
func TestFetchFromSkillHubCn_MissingArchiveIsAnInputError(t *testing.T) {
	newSkillHubServer(t, "half", http.StatusOK, nil, http.StatusNotFound)

	_, err := fetchFromSkillHubCn(context.Background(), &http.Client{}, "https://skillhub.cn/skills/half")
	if err == nil {
		t.Fatal("expected an error when the archive is missing")
	}
	if !isImportInputError(err) {
		t.Fatalf("error = %q, want a wrapped input error", err.Error())
	}
}

func TestFetchFromSkillHubCn_RejectsListingURL(t *testing.T) {
	newSkillHubServer(t, "skills", http.StatusOK, nil, http.StatusOK)

	_, err := fetchFromSkillHubCn(context.Background(), &http.Client{}, "https://skillhub.cn/skills")
	if err == nil {
		t.Fatal("expected the /skills listing URL to be rejected")
	}
	if !isImportInputError(err) {
		t.Fatalf("error = %q, want a wrapped input error", err.Error())
	}
	if !strings.Contains(err.Error(), "skillhub.cn/skills/{slug}") {
		t.Fatalf("error = %q, want the accepted URL forms", err.Error())
	}
}

// A bundle with no SKILL.md cannot become a skill; the failure names the
// archive rather than silently importing an empty skill.
func TestFetchFromSkillHubCn_ArchiveWithoutSkillMd(t *testing.T) {
	archive := buildTestZip(t, map[string]string{"README.md": "no skill here\n"})
	newSkillHubServer(t, "empty", http.StatusOK, archive, http.StatusOK)

	_, err := fetchFromSkillHubCn(context.Background(), &http.Client{}, "https://skillhub.cn/skills/empty")
	if err == nil {
		t.Fatal("expected an error for an archive without SKILL.md")
	}
	if !strings.Contains(err.Error(), "SKILL.md") {
		t.Fatalf("error = %q, want it to name SKILL.md", err.Error())
	}
}

// An oversized archive is rejected as a cap violation (413) instead of being
// buffered whole.
func TestFetchFromSkillHubCn_OversizedArchiveIsCapError(t *testing.T) {
	archive := buildTestZip(t, map[string]string{"SKILL.md": "---\nname: big\n---\nbody\n"})
	newSkillHubServer(t, "big", http.StatusOK, archive, http.StatusOK)

	// Shrink the cap for the assertion instead of allocating the real 16 MiB.
	prev := maxSkillHubArchiveSize
	maxSkillHubArchiveSize = 8
	t.Cleanup(func() { maxSkillHubArchiveSize = prev })

	_, err := fetchFromSkillHubCn(context.Background(), &http.Client{}, "https://skillhub.cn/skills/big")
	if err == nil {
		t.Fatal("expected a cap error for an oversized archive")
	}
	if !errors.Is(err, errImportCapExceeded) {
		t.Fatalf("error = %q, want errImportCapExceeded", err.Error())
	}
	if status, _ := importSkillErrorResponse(context.Background(), err); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", status)
	}
}

// A namespace the platform does not recognize must not hide a skill that is
// unique by slug: the import retries once unqualified.
func TestFetchFromSkillHubCn_UnknownNamespaceFallsBackToSlug(t *testing.T) {
	archive := buildTestZip(t, map[string]string{
		"SKILL.md": "---\nname: calendar\n---\n\nCalendar body.\n",
	})
	var namespaced, unqualified int
	withSkillHubFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/skills/calendar":
			if r.URL.Query().Get("namespace") != "" {
				namespaced++
				w.WriteHeader(http.StatusNotFound)
				return
			}
			unqualified++
			writeJSON(w, http.StatusOK, skillHubSkillResponse{
				Skill:         skillHubSkill{Summary: "Calendar management."},
				LatestVersion: skillHubVersion{Version: "1.0.0"},
			})
		case "/api/v1/download":
			if r.URL.Query().Get("namespace") != "" {
				namespaced++
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	})

	imported, err := fetchFromSkillHubCn(context.Background(), &http.Client{}, "https://skillhub.cn/skills/typo-handle/calendar")
	if err != nil {
		t.Fatalf("fetchFromSkillHubCn: %v", err)
	}
	if imported.name != "calendar" {
		t.Fatalf("name = %q, want calendar", imported.name)
	}
	if namespaced == 0 || unqualified == 0 {
		t.Fatalf("namespaced=%d unqualified=%d, want both attempted", namespaced, unqualified)
	}
	if _, ok := imported.origin["namespace"]; ok {
		t.Fatalf("origin.namespace = %v, want it dropped after the fallback", imported.origin["namespace"])
	}
}

// A skillhub_cn origin is refreshable, and a source_url that points at a
// different host is not (hand-edited config must not re-import from elsewhere).
func TestFetchImportedSkillFromOrigin_SkillHubCn(t *testing.T) {
	archive := buildTestZip(t, map[string]string{
		"SKILL.md": "---\nname: refreshed\n---\n\nFresh body.\n",
	})
	newSkillHubServer(t, "refreshed", http.StatusOK, archive, http.StatusOK)

	imported, err := fetchImportedSkillFromOrigin(context.Background(), &http.Client{}, skillOriginRef{
		Type:      "skillhub_cn",
		SourceURL: "https://skillhub.cn/skills/refreshed",
	})
	if err != nil {
		t.Fatalf("fetchImportedSkillFromOrigin: %v", err)
	}
	if imported.name != "refreshed" {
		t.Fatalf("name = %q, want refreshed", imported.name)
	}

	if _, err := fetchImportedSkillFromOrigin(context.Background(), &http.Client{}, skillOriginRef{
		Type:      "skillhub_cn",
		SourceURL: "https://clawhub.ai/owner/refreshed",
	}); !errors.Is(err, errSkillNotRefreshable) {
		t.Fatalf("error = %v, want errSkillNotRefreshable", err)
	}
}
