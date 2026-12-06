package skillbundle

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"testing"
)

func TestBuildManifestStableAcrossFileOrder(t *testing.T) {
	a := BuildManifest(Skill{
		ID:      "skill-1",
		Source:  SourceWorkspace,
		Name:    "deploy",
		Content: "main",
		Files: []File{
			{Path: "b.md", Content: "b"},
			{Path: "a.md", Content: "a"},
		},
	})
	b := BuildManifest(Skill{
		ID:      "skill-1",
		Source:  SourceWorkspace,
		Name:    "deploy",
		Content: "main",
		Files: []File{
			{Path: "a.md", Content: "a"},
			{Path: "b.md", Content: "b"},
		},
	})
	if a.Hash != b.Hash {
		t.Fatalf("hash depends on file order: %s != %s", a.Hash, b.Hash)
	}
}

func TestBuildManifestChangesWhenContentChanges(t *testing.T) {
	a := BuildManifest(Skill{ID: "skill-1", Source: SourceWorkspace, Name: "deploy", Content: "main"})
	b := BuildManifest(Skill{ID: "skill-1", Source: SourceWorkspace, Name: "deploy", Content: "changed"})
	if a.Hash == b.Hash {
		t.Fatal("hash did not change when content changed")
	}
}

func TestBuildManifestHashesBinaryFileBytes(t *testing.T) {
	// A binary asset travels as base64 but must hash as its exact bytes, so
	// the digest and size describe the file the runtime will see.
	binary := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff, 0xfe}
	manifest := BuildManifest(Skill{
		ID:      "skill-1",
		Source:  SourceWorkspace,
		Name:    "docs",
		Content: "main",
		Files: []File{
			{Path: "assets/logo.png", ContentBase64: base64.StdEncoding.EncodeToString(binary)},
		},
	})
	if len(manifest.Files) != 1 {
		t.Fatalf("files = %d, want 1", len(manifest.Files))
	}
	wantDigest := "sha256:" + hex.EncodeToString(sha256Sum(binary))
	if manifest.Files[0].SHA256 != wantDigest {
		t.Errorf("file digest = %s, want %s", manifest.Files[0].SHA256, wantDigest)
	}
	if manifest.Files[0].SizeBytes != int64(len(binary)) {
		t.Errorf("file size = %d, want %d", manifest.Files[0].SizeBytes, len(binary))
	}
	// The base64 text is longer than the bytes; a manifest that counted the
	// text would report the wrong size. The total is SKILL.md + the asset.
	if want := int64(len("main") + len(binary)); manifest.SizeBytes != want {
		t.Errorf("manifest size = %d, want %d", manifest.SizeBytes, want)
	}
}

func TestBuildManifestBinaryAndTextDiffer(t *testing.T) {
	// Same path, same "shape": one text, one binary. They must not collide.
	text := BuildManifest(Skill{
		ID: "skill-1", Source: SourceWorkspace, Name: "s", Content: "main",
		Files: []File{{Path: "a.bin", Content: "hello"}},
	})
	binary := BuildManifest(Skill{
		ID: "skill-1", Source: SourceWorkspace, Name: "s", Content: "main",
		Files: []File{{Path: "a.bin", ContentBase64: base64.StdEncoding.EncodeToString([]byte("hello"))}},
	})
	if text.Hash == binary.Hash {
		t.Fatal("text and binary files with identical bytes must not share a manifest hash")
	}
}

// TestBuildManifestTextEncodingUnchanged pins the pre-DO-375 text encoding:
// existing manifests and daemon skill caches must stay valid across the
// upgrade, so adding binary support must not re-hash text files.
func TestBuildManifestTextEncodingUnchanged(t *testing.T) {
	manifest := BuildManifest(Skill{
		ID:          "skill-1",
		Source:      SourceWorkspace,
		Name:        "deploy",
		Description: "desc",
		Content:     "main",
		Files:       []File{{Path: "a.md", Content: "a"}},
	})
	// The digest is stable for a fixed input; assert it against a recomputation
	// using the documented v1 framing rather than a hard-coded constant that
	// would break on any intentional format change.
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s\n", 2, "v1")
	for _, part := range []string{SourceWorkspace, "skill-1", "deploy", "desc", "main"} {
		fmt.Fprintf(h, "%d:%s\n", len(part), part)
	}
	fmt.Fprintf(h, "%d:%s\n", len("a.md"), "a.md")
	fmt.Fprintf(h, "%d:%s\n", len("sha256:"+hex.EncodeToString(sha256Sum([]byte("a")))), "sha256:"+hex.EncodeToString(sha256Sum([]byte("a"))))
	fmt.Fprintf(h, "%d:%s\n", len("a"), "a")
	want := "sha256:" + hex.EncodeToString(h.Sum(nil))
	if manifest.Hash != want {
		t.Fatalf("hash = %s, want %s (text framing changed)", manifest.Hash, want)
	}
}

func sha256Sum(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}
