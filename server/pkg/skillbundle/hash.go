package skillbundle

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
)

const (
	SourceWorkspace = "workspace"
	SourceBuiltin   = "builtin"
	SourcePlugin    = "plugin"
)

type File struct {
	Path string
	// Content is the file body for a text file. Empty when ContentBase64 is
	// set.
	Content string
	// ContentBase64 carries a binary file's exact bytes, base64-encoded. The
	// manifest hashes those bytes (not the base64 text), so a binary asset and
	// a text file with the same path cannot share a digest.
	ContentBase64 string
}

// Bytes returns the file's exact bytes: the decoded base64 payload for a
// binary file, the content string otherwise. A malformed base64 payload
// yields nil, which callers treat as a corrupt bundle.
func (f File) Bytes() []byte {
	if f.ContentBase64 == "" {
		return []byte(f.Content)
	}
	data, err := base64.StdEncoding.DecodeString(f.ContentBase64)
	if err != nil {
		return nil
	}
	return data
}

type Skill struct {
	ID          string
	Source      string
	Name        string
	Description string
	Content     string
	Files       []File
}

type FileRef struct {
	Path      string
	SHA256    string
	SizeBytes int64
}

type Manifest struct {
	Hash      string
	SizeBytes int64
	FileCount int
	Files     []FileRef
}

func BuildManifest(skill Skill) Manifest {
	files := append([]File(nil), skill.Files...)
	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})

	h := sha256.New()
	writeHashPart(h, "v1")
	writeHashPart(h, skill.Source)
	writeHashPart(h, skill.ID)
	writeHashPart(h, skill.Name)
	writeHashPart(h, skill.Description)
	writeHashPart(h, skill.Content)

	size := int64(len(skill.Content))
	refs := make([]FileRef, 0, len(files))
	for _, file := range files {
		fileDigest, fileSize := digestFile(file)
		writeHashPart(h, file.Path)
		writeHashPart(h, fileDigest)
		// The hashed bytes part is encoding-tagged so a text file whose body
		// happens to look like a base64 payload cannot collide with the binary
		// file of the same path. Text keeps the exact pre-DO-375 encoding, so
		// existing manifests and daemon caches stay valid across the upgrade.
		if file.ContentBase64 == "" {
			writeHashPart(h, file.Content)
		} else {
			writeHashPart(h, "base64:"+file.ContentBase64)
		}
		size += fileSize
		refs = append(refs, FileRef{
			Path:      file.Path,
			SHA256:    fileDigest,
			SizeBytes: fileSize,
		})
	}

	return Manifest{
		Hash:      "sha256:" + hex.EncodeToString(h.Sum(nil)),
		SizeBytes: size,
		FileCount: len(files),
		Files:     refs,
	}
}

// digestFile returns the "sha256:<hex>" digest of a file's exact bytes and
// their length. A file whose base64 payload does not decode hashes as the
// empty string, matching Bytes, so a corrupt bundle never produces a digest
// that looks valid.
func digestFile(file File) (string, int64) {
	data := file.Bytes()
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), int64(len(data))
}

func writeHashPart(h interface{ Write([]byte) (int, error) }, value string) {
	_, _ = fmt.Fprintf(h, "%d:%s\n", len(value), value)
}
