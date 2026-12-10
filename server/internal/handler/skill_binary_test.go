package handler

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
)

// pngFixture is a real PNG header followed by bytes that are not valid UTF-8,
// so it can only survive as a binary asset.
var pngFixture = append([]byte("\x89PNG\r\n\x1a\n"), 0x00, 0x00, 0xff, 0xfe, 0x80)

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// listSkillFilesAsUser reads the file list with bodies as the given user.
func listSkillFilesAsUser(t *testing.T, userID, skillID string) []SkillFileResponse {
	t.Helper()
	req := withURLParam(newRequest(http.MethodGet, "/api/skills/"+skillID+"/files", nil), "id", skillID)
	var files []SkillFileResponse
	testutil.Call(t, testHandler.ListSkillFiles, req).Want(http.StatusOK).JSON(&files)
	return files
}

// A binary supporting file must survive create -> list -> metadata unchanged
// (DO-375 acceptance: byte-identical round trip).
func TestSkillFileBinaryRoundTrip(t *testing.T) {
	var created SkillWithFilesResponse
	testutil.Call(t, testHandler.CreateSkill, newRequest(http.MethodPost, "/api/skills", CreateSkillRequest{
		Name:    "binary-roundtrip",
		Content: "---\nname: binary-roundtrip\n---\nbody\n",
		Files: []CreateSkillFileRequest{
			{Path: "assets/logo.png", ContentBase64: base64.StdEncoding.EncodeToString(pngFixture)},
			{Path: "notes.md", Content: "# notes\n"},
		},
	})).Want(http.StatusCreated).JSON(&created)
	t.Cleanup(func() {
		testPool.Exec(t.Context(), `DELETE FROM skill_version WHERE skill_id = $1`, created.ID)
		testPool.Exec(t.Context(), `DELETE FROM skill WHERE id = $1`, created.ID)
	})

	files := listSkillFilesAsUser(t, testUserID, created.ID)
	if len(files) != 2 {
		t.Fatalf("files = %d, want 2", len(files))
	}
	byPath := map[string]SkillFileResponse{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	binary := byPath["assets/logo.png"]
	if binary.Content != "" {
		t.Errorf("binary content = %q, want empty", binary.Content)
	}
	decoded, err := base64.StdEncoding.DecodeString(binary.ContentBase64)
	if err != nil {
		t.Fatalf("decode content_base64: %v", err)
	}
	if !bytes.Equal(decoded, pngFixture) {
		t.Fatalf("bytes = %v, want %v", decoded, pngFixture)
	}
	if got := byPath["notes.md"]; got.Content != "# notes\n" || got.ContentBase64 != "" {
		t.Errorf("notes.md = %+v, want text", got)
	}

	// The metadata listing must describe the real bytes, not the empty placeholder.
	req := withURLParam(newRequest(http.MethodGet, "/api/skills/"+created.ID+"/files?include=metadata", nil), "id", created.ID)
	var meta []SkillFileMetadataResponse
	testutil.Call(t, testHandler.ListSkillFiles, req).Want(http.StatusOK).JSON(&meta)
	for _, m := range meta {
		if m.Path != "assets/logo.png" {
			continue
		}
		if m.Size != int64(len(pngFixture)) {
			t.Errorf("size = %d, want %d", m.Size, len(pngFixture))
		}
		if m.ContentHash != sha256HexBytes(pngFixture) {
			t.Errorf("hash = %s, want %s", m.ContentHash, sha256HexBytes(pngFixture))
		}
	}
}

// Restoring an old version must bring the binary asset back byte-for-byte.
func TestSkillVersionRestoreKeepsBinary(t *testing.T) {
	var created SkillWithFilesResponse
	testutil.Call(t, testHandler.CreateSkill, newRequest(http.MethodPost, "/api/skills", CreateSkillRequest{
		Name:    "binary-restore",
		Content: "v1",
		Files: []CreateSkillFileRequest{
			{Path: "assets/logo.png", ContentBase64: base64.StdEncoding.EncodeToString(pngFixture)},
		},
	})).Want(http.StatusCreated).JSON(&created)
	t.Cleanup(func() {
		testPool.Exec(t.Context(), `DELETE FROM skill_version WHERE skill_id = $1`, created.ID)
		testPool.Exec(t.Context(), `DELETE FROM skill WHERE id = $1`, created.ID)
	})

	// Overwrite with a text-only bundle, then restore the first version.
	updateSkillForVersionTest(t, created.ID, UpdateSkillRequest{Content: ptr("v2"), Files: []CreateSkillFileRequest{}})
	versions := listVersions(t, created.ID)
	if len(versions) < 2 {
		t.Fatalf("versions = %d, want at least 2", len(versions))
	}
	var restoreTarget int32
	for _, v := range versions {
		if v.Version == 1 {
			restoreTarget = v.Version
		}
	}
	if restoreTarget != 1 {
		t.Fatalf("version 1 not found in %+v", versions)
	}

	req := skillVersionRequest(http.MethodPost, created.ID, "1", "/restore")
	testutil.Call(t, testHandler.RestoreSkillVersion, req).Want(http.StatusOK)

	files := listSkillFilesAsUser(t, testUserID, created.ID)
	if len(files) != 1 || files[0].Path != "assets/logo.png" {
		t.Fatalf("files after restore = %+v", files)
	}
	decoded, err := base64.StdEncoding.DecodeString(files[0].ContentBase64)
	if err != nil {
		t.Fatalf("decode content_base64: %v", err)
	}
	if !bytes.Equal(decoded, pngFixture) {
		t.Fatalf("restored bytes = %v, want %v", decoded, pngFixture)
	}
}

// The archive import path must accept a bundle carrying an asset far above the
// old 1 MiB cap and keep it byte-identical (DO-375 acceptance). The asset is
// 4 MiB rather than the full 100 MiB cap so the package stays inside its
// timeout under -race; the cap itself is pinned by
// TestSkillBinarySizeCapsAreAtLeast100MiB and a 100 MiB import was verified
// manually against a local database.
func TestImportSkillArchiveKeepsLargeBinary(t *testing.T) {
	const assetSize = 4 << 20
	asset := make([]byte, assetSize)
	for i := range asset {
		asset[i] = byte(i % 251)
	}
	// Make sure the payload is not valid UTF-8, so it must be stored as binary.
	asset[0] = 0xff
	asset[1] = 0xfe

	data := buildTestZipBytes(t, map[string][]byte{
		"big/SKILL.md":        []byte("---\nname: big-binary\n---\nbody\n"),
		"big/assets/blob.bin": asset,
	})
	req, _ := multipartUpload(t, "big-binary.skill", data)
	req.Header.Set("X-Workspace-ID", testWorkspaceID)
	req.Header.Set("X-User-ID", testUserID)

	var result SkillImportResult
	testutil.Call(t, testHandler.ImportSkill, req).Want(http.StatusCreated).JSON(&result)
	if result.Skill == nil {
		t.Fatal("import returned no skill")
	}
	t.Cleanup(func() {
		testPool.Exec(t.Context(), `DELETE FROM skill_version WHERE skill_id = $1`, result.Skill.ID)
		testPool.Exec(t.Context(), `DELETE FROM skill WHERE id = $1`, result.Skill.ID)
	})

	files := listSkillFilesAsUser(t, testUserID, result.Skill.ID)
	if len(files) != 1 {
		t.Fatalf("files = %d, want 1", len(files))
	}
	decoded, err := base64.StdEncoding.DecodeString(files[0].ContentBase64)
	if err != nil {
		t.Fatalf("decode content_base64: %v", err)
	}
	if !bytes.Equal(decoded, asset) {
		t.Fatalf("imported bytes differ: got %d bytes, want %d", len(decoded), len(asset))
	}
}

// The caps must stay sized for binary assets: a regression to the old 1 MiB /
// 8 MiB limits would silently drop exactly the files this change exists to keep.
func TestSkillBinarySizeCapsAreAtLeast100MiB(t *testing.T) {
	const want = 100 << 20
	if maxImportFileSize < want {
		t.Errorf("maxImportFileSize = %d, want >= %d", maxImportFileSize, want)
	}
	if maxImportTotalSize < want {
		t.Errorf("maxImportTotalSize = %d, want >= %d", maxImportTotalSize, want)
	}
	if maxImportArchiveUploadSize < maxImportTotalSize {
		t.Errorf("maxImportArchiveUploadSize = %d, want >= maxImportTotalSize %d", maxImportArchiveUploadSize, maxImportTotalSize)
	}
}

// buildTestZipWithOversizedEntry returns a .skill archive whose SKILL.md is
// tiny but whose supporting entry decompresses to just over the per-file cap.
// The entry is written deflated (Go's default), so the archive itself is small;
// the importer must detect the oversize while streaming the decompressed bytes.
func buildTestZipWithOversizedEntry(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	skillW, err := zw.Create("big/SKILL.md")
	if err != nil {
		t.Fatalf("create SKILL.md: %v", err)
	}
	if _, err := skillW.Write([]byte("---\nname: oversize\n---\nbody\n")); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	w, err := zw.Create("big/assets/too-big.bin")
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	// Zero bytes deflate to almost nothing but the importer reads them back in
	// full, so this exercises the per-file cap without a 100 MiB source file.
	zeros := make([]byte, 64<<10)
	for remaining := int64(maxImportFileSize + 1); remaining > 0; {
		chunk := int64(len(zeros))
		if remaining < chunk {
			chunk = remaining
		}
		if _, err := w.Write(zeros[:chunk]); err != nil {
			t.Fatalf("write zeros: %v", err)
		}
		remaining -= chunk
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// An archive whose supporting file exceeds the per-file cap must fail the
// import with a 413 and leave no partial skill behind — silently dropping the
// asset (and returning 201) is exactly the pre-DO-375 defect (DO-375 rework).
func TestImportSkillArchiveRejectsOversizedFile(t *testing.T) {
	withTinyImportCaps(t)
	if testing.Short() {
		t.Skip("decompresses an entry just over the per-file cap")
	}
	data := buildTestZipWithOversizedEntry(t)
	req, _ := multipartUpload(t, "oversize.skill", data)
	req.Header.Set("X-Workspace-ID", testWorkspaceID)
	req.Header.Set("X-User-ID", testUserID)

	w := httptest.NewRecorder()
	testHandler.ImportSkill(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %.300s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "too-big.bin") {
		t.Fatalf("error must name the offending file: %.300s", w.Body.String())
	}

	var created int
	if err := testPool.QueryRow(t.Context(), `SELECT count(*) FROM skill WHERE workspace_id = $1 AND name = 'oversize'`, testWorkspaceID).Scan(&created); err != nil || created != 0 {
		t.Fatalf("oversized import persisted a partial skill: count=%d, error=%v", created, err)
	}
}
