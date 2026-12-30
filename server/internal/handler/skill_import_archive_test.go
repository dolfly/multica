package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/testutil"
)

// buildTestZip packs the given path->content map into an in-memory zip and
// returns its bytes. A path ending in "/" is written as a directory entry.
func buildTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		if strings.HasSuffix(name, "/") {
			if _, err := zw.Create(name); err != nil {
				t.Fatalf("create dir entry %q: %v", name, err)
			}
			continue
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create entry %q: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write entry %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func filePaths(imported *importedSkill) []string {
	paths := make([]string, 0, len(imported.files))
	for _, f := range imported.files {
		paths = append(paths, f.path)
	}
	return paths
}

func fileContent(imported *importedSkill, path string) (string, bool) {
	for _, f := range imported.files {
		if f.path == path {
			return f.content, true
		}
	}
	return "", false
}

const testSkillMd = `---
name: review-helper
description: Reviews code changes
---

# Review Helper

Do the review.
`

func TestParseSkillArchive_NestedWrapper(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"review-helper/":                "",
		"review-helper/SKILL.md":        testSkillMd,
		"review-helper/scripts/run.sh":  "echo hi",
		"review-helper/references/g.md": "guide",
	})

	imported, err := parseSkillArchive(data, "review-helper.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if imported.name != "review-helper" {
		t.Errorf("name = %q, want review-helper", imported.name)
	}
	if imported.description != "Reviews code changes" {
		t.Errorf("description = %q", imported.description)
	}
	if !strings.Contains(imported.content, "# Review Helper") {
		t.Errorf("content missing SKILL.md body: %q", imported.content)
	}
	got := filePaths(imported)
	want := map[string]bool{"scripts/run.sh": true, "references/g.md": true}
	if len(got) != len(want) {
		t.Fatalf("files = %v, want keys %v", got, want)
	}
	for _, p := range got {
		if !want[p] {
			t.Errorf("unexpected file %q (SKILL.md must not be a supporting file)", p)
		}
	}
	if c, ok := fileContent(imported, "scripts/run.sh"); !ok || c != "echo hi" {
		t.Errorf("scripts/run.sh content = %q, ok=%v", c, ok)
	}
}

func TestParseSkillArchive_RootLayout(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"SKILL.md":          testSkillMd,
		"references/doc.md": "doc",
	})
	imported, err := parseSkillArchive(data, "anything.zip")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if imported.name != "review-helper" {
		t.Errorf("name = %q, want review-helper", imported.name)
	}
	if got := filePaths(imported); len(got) != 1 || got[0] != "references/doc.md" {
		t.Errorf("files = %v, want [references/doc.md]", got)
	}
}

func TestParseSkillArchive_NormalizesWindowsEntrySeparators(t *testing.T) {
	for _, tc := range []struct {
		name     string
		entries  map[string]string
		wantPath string
	}{
		{
			name: "root layout",
			entries: map[string]string{
				"SKILL.md":           testSkillMd,
				`agents\openai.yaml`: "model: openai",
			},
			wantPath: "agents/openai.yaml",
		},
		{
			name: "wrapper layout",
			entries: map[string]string{
				`review-helper\SKILL.md`:           testSkillMd,
				`review-helper\agents\openai.yaml`: "model: openai",
			},
			wantPath: "agents/openai.yaml",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := buildTestZip(t, tc.entries)
			imported, err := parseSkillArchive(data, "review-helper.zip")
			if err != nil {
				t.Fatalf("parseSkillArchive: %v", err)
			}
			if got := filePaths(imported); len(got) != 1 || got[0] != tc.wantPath {
				t.Fatalf("files = %v, want [%s]", got, tc.wantPath)
			}
			if strings.Contains(imported.files[0].path, `\`) {
				t.Fatalf("stored path %q still contains a backslash", imported.files[0].path)
			}
		})
	}
}

func TestParseSkillArchive_NoSkillMd(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"my-skill/notes.md": "hello",
	})
	if _, err := parseSkillArchive(data, "x.skill"); err == nil {
		t.Fatal("expected error when archive has no SKILL.md")
	}
}

func TestParseSkillArchive_InvalidZip(t *testing.T) {
	if _, err := parseSkillArchive([]byte("not a zip"), "x.skill"); err == nil {
		t.Fatal("expected error for non-zip data")
	}
}

func TestParseSkillArchive_RejectsUnsafeSkillMdPath(t *testing.T) {
	// A SKILL.md whose only candidate path is absolute or traversal must not be
	// accepted as the primary content; the archive is treated as having none.
	for _, name := range []string{
		"../escape/SKILL.md",
		"/abs/SKILL.md",
		`..\escape\SKILL.md`,
		`\abs\SKILL.md`,
		`C:\abs\SKILL.md`,
		`C:relative\SKILL.md`,
		`.\C:\abs\SKILL.md`,
		`\\server\share\SKILL.md`,
		"unsafe\x00/SKILL.md",
	} {
		data := buildTestZip(t, map[string]string{name: testSkillMd})
		if _, err := parseSkillArchive(data, "x.skill"); err == nil {
			t.Errorf("expected rejection for unsafe SKILL.md path %q", name)
		}
	}
}

func TestParseSkillArchive_DropsTraversalAndJunk(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"s/SKILL.md":     testSkillMd,
		"s/../evil.sh":   "pwn",       // zip-slip out of the skill root
		"s/.git/config":  "secret",    // dotfile dir
		"s/.DS_Store":    "junk",      // dotfile
		"__MACOSX/s/._x": "applemeta", // mac noise (outside root anyway)
		"s/LICENSE":      "MIT",       // license excluded
		"s/keep.md":      "real",      // legitimate asset
	})
	imported, err := parseSkillArchive(data, "s.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	got := filePaths(imported)
	if len(got) != 1 || got[0] != "keep.md" {
		t.Fatalf("files = %v, want only [keep.md]", got)
	}
}

func TestParseSkillArchive_DropsUnsafeWindowsSupportingPaths(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"SKILL.md":             testSkillMd,
		`..\escape.txt`:        "outside",
		`\absolute.txt`:        "absolute",
		`C:\absolute.txt`:      "drive absolute",
		`C:drive-relative.txt`: "drive relative",
		`\\server\share.txt`:   "unc",
		"unsafe\x00/file.txt":  "nul",
		`safe\nested/file.md`:  "keep",
	})
	imported, err := parseSkillArchive(data, "s.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if got := filePaths(imported); len(got) != 1 || got[0] != "safe/nested/file.md" {
		t.Fatalf("files = %v, want only [safe/nested/file.md]", got)
	}
}

func TestParseSkillArchive_DropsDrivePathAfterWrapperRemoval(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		`s\SKILL.md`:        testSkillMd,
		`s\C:\absolute.txt`: "drive absolute",
		`s\C:relative.txt`:  "drive relative",
		`s\safe.txt`:        "keep",
	})
	imported, err := parseSkillArchive(data, "s.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if got := filePaths(imported); len(got) != 1 || got[0] != "safe.txt" {
		t.Fatalf("files = %v, want only [safe.txt]", got)
	}
}

func TestParseSkillArchive_RejectsCanonicalSkillMdCollision(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"SKILL.md":   testSkillMd,
		`.\SKILL.md`: testSkillMd,
	})
	if _, err := parseSkillArchive(data, "s.skill"); err == nil || !strings.Contains(err.Error(), "same path") {
		t.Fatalf("error = %v, want canonical path collision", err)
	}
}

func TestParseSkillArchive_RejectsCanonicalSupportingFileCollision(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"SKILL.md":           testSkillMd,
		`agents\openai.yaml`: "windows",
		"agents/openai.yaml": "slash",
	})
	if _, err := parseSkillArchive(data, "s.skill"); err == nil || !strings.Contains(err.Error(), "same path") {
		t.Fatalf("error = %v, want canonical path collision", err)
	}
}

func TestParseSkillArchive_KeepsPngAsset(t *testing.T) {
	png := []byte("\x89PNG\x00binary")
	data := buildTestZipBytes(t, map[string][]byte{
		"s/SKILL.md": []byte(testSkillMd),
		"s/logo.png": png,
		"s/note.txt": []byte("text"),
	})
	imported, err := parseSkillArchive(data, "s.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if got := filePaths(imported); !equalStringSlices(got, []string{"logo.png", "note.txt"}) {
		t.Errorf("files = %v, want [logo.png note.txt]", got)
	}
	if got, ok := binaryFile(imported, "logo.png"); !ok || !bytes.Equal(got, png) {
		t.Errorf("logo.png = %v (ok=%v), want %v", got, ok, png)
	}
}

func TestParseSkillArchive_SizeLimits(t *testing.T) {
	data := strings.Repeat("x", 1100013)
	imported, err := parseSkillArchive(buildTestZip(t, map[string]string{
		"SKILL.md": testSkillMd, "data/index.json": data,
	}), "s.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if got, ok := fileContent(imported, "data/index.json"); !ok || got != data {
		t.Errorf("supporting file over 1 MiB was dropped or changed: ok=%v, %d bytes", ok, len(got))
	}

	if _, err := parseSkillArchive(buildTestZip(t, map[string]string{
		"SKILL.md": testSkillMd + strings.Repeat("x", 1<<20),
	}), "s.skill"); err == nil {
		t.Error("SKILL.md over 1 MiB must be rejected")
	}
}

func TestParseSkillArchive_NameFallbackToWrapperDir(t *testing.T) {
	noName := "# Title only\n\nNo frontmatter name here.\n"
	data := buildTestZip(t, map[string]string{
		"cool-skill/SKILL.md": noName,
	})
	imported, err := parseSkillArchive(data, "ignored.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if imported.name != "cool-skill" {
		t.Errorf("name = %q, want cool-skill (wrapper dir fallback)", imported.name)
	}
}

func TestParseSkillArchive_NameFallbackToFilename(t *testing.T) {
	noName := "# Title only\n"
	data := buildTestZip(t, map[string]string{
		"SKILL.md": noName,
	})
	imported, err := parseSkillArchive(data, "My-Thing.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if imported.name != "My-Thing" {
		t.Errorf("name = %q, want My-Thing (filename fallback)", imported.name)
	}
}

// --- Handler-level tests: the multipart /api/skills/import archive path ---

func skillMdWithName(name, desc string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n\nBody.\n"
}

func newSkillArchiveImportRequest(userID string, archive []byte, filename, onConflict string) *http.Request {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, _ := writer.CreateFormFile("file", filename)
	_, _ = part.Write(archive)
	if onConflict != "" {
		_ = writer.WriteField("on_conflict", onConflict)
	}
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/skills/import", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-User-ID", userID)
	req.Header.Set("X-Workspace-ID", testWorkspaceID)
	return req
}

func TestImportSkill_ArchiveUploadCreatesSkill(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	name := "archive-create-" + t.Name()
	archive := buildTestZip(t, map[string]string{
		name + "/SKILL.md":       skillMdWithName(name, "From archive"),
		name + "/scripts/run.sh": "echo hi",
	})
	t.Cleanup(func() {
		_, _ = testPool.Exec(context.Background(), testutil.DeleteSkillsWhere("workspace_id = $1 AND name = $2"), testWorkspaceID, name)
	})

	w := httptest.NewRecorder()
	testHandler.ImportSkill(w, newSkillArchiveImportRequest(testUserID, archive, name+".skill", "fail"))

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
	if body.Skill.Name != name {
		t.Errorf("name = %q, want %q", body.Skill.Name, name)
	}
	found := false
	for _, f := range body.Skill.Files {
		if f.Path == "scripts/run.sh" {
			found = true
		}
	}
	if !found {
		t.Errorf("scripts/run.sh missing from imported files: %#v", body.Skill.Files)
	}
}

func TestImportSkill_ArchiveUploadConflictSkip(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	namePrefix := "archive-skip"
	skillName := namePrefix + "-" + t.Name()
	existingID := insertHandlerTestSkill(t, namePrefix, "# Existing")
	archive := buildTestZip(t, map[string]string{
		skillName + "/SKILL.md": skillMdWithName(skillName, "From archive"),
	})

	w := httptest.NewRecorder()
	testHandler.ImportSkill(w, newSkillArchiveImportRequest(testUserID, archive, skillName+".skill", "skip"))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var body SkillImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "skipped" {
		t.Fatalf("status = %q, want skipped", body.Status)
	}
	if body.ExistingSkill == nil || body.ExistingSkill.ID != existingID {
		t.Fatalf("existing_skill = %#v", body.ExistingSkill)
	}
}

func TestImportSkill_ArchiveUploadRejectsNonZip(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test DB not configured")
	}
	w := httptest.NewRecorder()
	testHandler.ImportSkill(w, newSkillArchiveImportRequest(testUserID, []byte("not a zip at all"), "bad.skill", "fail"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
}

// buildTestZipBytes is buildTestZip for entries that are not valid UTF-8.
func buildTestZipBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create entry %q: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write entry %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// binaryFile returns a supporting file's exact bytes from an import result.
func binaryFile(imported *importedSkill, path string) ([]byte, bool) {
	for _, f := range imported.files {
		if f.path == path {
			return f.binary, true
		}
	}
	return nil, false
}

// An archive carrying a png and a font must keep both byte-for-byte (DO-375).
func TestParseSkillArchive_KeepsBinaryAssets(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0xff, 0xfe}
	font := []byte{0x00, 0x01, 0x00, 0x00, 0xff, 0xd8}
	data := buildTestZipBytes(t, map[string][]byte{
		"docs/SKILL.md":        []byte(testSkillMd),
		"docs/assets/logo.png": png,
		"docs/fonts/Inter.ttf": font,
		"docs/notes.md":        []byte("# notes\n"),
	})

	imported, err := parseSkillArchive(data, "docs.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}

	if got := filePaths(imported); !equalStringSlices(got, []string{"assets/logo.png", "fonts/Inter.ttf", "notes.md"}) {
		t.Fatalf("paths = %v", got)
	}
	for path, want := range map[string][]byte{"assets/logo.png": png, "fonts/Inter.ttf": font} {
		got, ok := binaryFile(imported, path)
		if !ok {
			t.Fatalf("%s missing from import", path)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s bytes = %v, want %v", path, got, want)
		}
	}
	// The text file must stay text, not be reclassified as binary.
	if content, _ := fileContent(imported, "notes.md"); content != "# notes\n" {
		t.Errorf("notes.md content = %q", content)
	}
	if data, _ := binaryFile(imported, "notes.md"); data != nil {
		t.Errorf("notes.md stored as binary, want text")
	}
}

// A text file with an unlisted extension stays text; a binary blob with no
// extension is still binary. The bytes decide, not the name.
func TestParseSkillArchive_ClassifiesByContent(t *testing.T) {
	blob := []byte{0xff, 0xfe, 0x00, 0x80}
	data := buildTestZipBytes(t, map[string][]byte{
		"SKILL.md":     []byte(testSkillMd),
		"weights.bin":  blob,
		"notes.fmt123": []byte("plain text\n"),
	})

	imported, err := parseSkillArchive(data, "s.skill")
	if err != nil {
		t.Fatalf("parseSkillArchive: %v", err)
	}
	if got, ok := binaryFile(imported, "weights.bin"); !ok || !bytes.Equal(got, blob) {
		t.Errorf("weights.bin = %v (ok=%v), want %v", got, ok, blob)
	}
	if content, _ := fileContent(imported, "notes.fmt123"); content != "plain text\n" {
		t.Errorf("notes.fmt123 = %q, want text", content)
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// importedSkillFileRequests must carry binary assets as base64 so the JSON hop
// to the client and the daemon cannot corrupt them.
func TestImportedSkillFileRequests_CarriesBinaryAsBase64(t *testing.T) {
	blob := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff}
	imported := &importedSkill{}
	if err := imported.addFile("assets/logo.png", blob); err != nil {
		t.Fatalf("addFile: %v", err)
	}
	if err := imported.addFile("notes.md", []byte("# notes\n")); err != nil {
		t.Fatalf("addFile: %v", err)
	}

	files := importedSkillFileRequests(imported)
	if len(files) != 2 {
		t.Fatalf("files = %d, want 2", len(files))
	}
	byPath := map[string]CreateSkillFileRequest{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	if got := byPath["assets/logo.png"].ContentBase64; got == "" {
		t.Fatal("binary asset has no ContentBase64")
	}
	if !bytes.Equal(byPath["assets/logo.png"].Bytes(), blob) {
		t.Errorf("decoded bytes = %v, want %v", byPath["assets/logo.png"].Bytes(), blob)
	}
	if byPath["notes.md"].IsBinary() {
		t.Error("text file classified as binary")
	}
	if got := byPath["notes.md"].Content; got != "# notes\n" {
		t.Errorf("notes.md content = %q", got)
	}
}

// A malformed base64 payload must not be persisted as text (which would
// silently corrupt the file); it is stored as an empty binary asset.
func TestSkillFileWriteParams_MalformedBase64StaysBinary(t *testing.T) {
	params := skillFileWriteParams(pgtype.UUID{}, CreateSkillFileRequest{
		Path:          "assets/logo.png",
		Content:       "corrupted text",
		ContentBase64: "!!!not base64!!!",
	})
	if params.Content != "" {
		t.Errorf("content = %q, want empty", params.Content)
	}
	if len(params.BinaryContent) != 0 {
		t.Errorf("binary content = %v, want empty", params.BinaryContent)
	}
}

// multipartUpload builds a multipart body carrying one file field.
func multipartUpload(t *testing.T, filename string, content []byte) (*http.Request, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/skills/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, mw.FormDataContentType()
}

var _ = json.Marshal
var _ = context.Background
