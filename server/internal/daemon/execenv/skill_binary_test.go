package execenv

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// A binary supporting file must be written to the skill directory as its exact
// bytes. Writing Content (or the base64 text) in its place is the corruption
// that made an imported skill's images and fonts unusable at runtime (DO-375).
func TestWriteSkillFilesWritesBinaryBytes(t *testing.T) {
	t.Parallel()

	png := append([]byte("\x89PNG\r\n\x1a\n"), 0x00, 0xff, 0xfe, 0x80)
	skills := []SkillContextForEnv{{
		Name:    "docs",
		Content: "---\nname: docs\n---\nbody\n",
		Files: []SkillFileContextForEnv{
			{Path: "assets/logo.png", ContentBase64: base64.StdEncoding.EncodeToString(png)},
			{Path: "notes.md", Content: "# notes\n"},
		},
	}}

	dir := t.TempDir()
	if err := writeSkillFiles(dir, skills, nil); err != nil {
		t.Fatalf("writeSkillFiles: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "docs", "assets", "logo.png"))
	if err != nil {
		t.Fatalf("read written asset: %v", err)
	}
	if !bytes.Equal(got, png) {
		t.Fatalf("asset bytes = %v, want %v", got, png)
	}
	text, err := os.ReadFile(filepath.Join(dir, "docs", "notes.md"))
	if err != nil {
		t.Fatalf("read written text file: %v", err)
	}
	if string(text) != "# notes\n" {
		t.Fatalf("notes.md = %q", text)
	}
}

// A malformed base64 payload must fail the write instead of silently producing
// a corrupt file.
func TestWriteSkillFilesRejectsMalformedBinary(t *testing.T) {
	t.Parallel()

	skills := []SkillContextForEnv{{
		Name:    "docs",
		Content: "body",
		Files: []SkillFileContextForEnv{
			{Path: "assets/logo.png", ContentBase64: "!!!not base64!!!"},
		},
	}}

	if err := writeSkillFiles(t.TempDir(), skills, nil); err == nil {
		t.Fatal("expected an error for malformed base64 content")
	}
}

// QwenPaw's workspace writer must materialise binary assets the same way.
func TestQwenpawWorkspaceWritesBinaryBytes(t *testing.T) {
	t.Parallel()

	png := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff}
	root := t.TempDir()
	skills := []SkillContextForEnv{{
		Name:    "docs",
		Content: "body",
		Files: []SkillFileContextForEnv{
			{Path: "assets/logo.png", ContentBase64: base64.StdEncoding.EncodeToString(png)},
		},
	}}

	if err := prepareQwenpawWorkspace(root, skills, slog.Default()); err != nil {
		t.Fatalf("prepareQwenpawWorkspace: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "skills", "docs", "assets", "logo.png"))
	if err != nil {
		t.Fatalf("read written asset: %v", err)
	}
	if !bytes.Equal(got, png) {
		t.Fatalf("asset bytes = %v, want %v", got, png)
	}
}
