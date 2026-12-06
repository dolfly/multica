package skill

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// IsLikelyBinaryFilePath reports whether the file's extension indicates a
// non-text payload. Conservative blacklist — extensions not on the list are
// assumed text and pass through.
//
// It is a cheap pre-check on the extension, used where the bytes are not read
// anyway (a directory walk deciding whether to descend, a size pre-check on
// tree metadata) and as the frontend's mirror of the server rules. Where the
// bytes are in hand, IsBinaryBytes is the actual guarantee — an unlisted
// extension (.safetensors, .parquet, a no-extension blob) is binary too.
func IsLikelyBinaryFilePath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case
		// images
		".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tiff", ".ico", ".heic",
		// fonts
		".ttf", ".otf", ".woff", ".woff2", ".eot",
		// archives
		".zip", ".gz", ".tar", ".bz2", ".7z", ".rar",
		// documents (binary office)
		".pdf", ".docx", ".xlsx", ".pptx", ".doc", ".xls", ".ppt",
		// media
		".mp3", ".mp4", ".wav", ".avi", ".mov", ".webm", ".m4a", ".flac",
		// compiled / executable
		".exe", ".dll", ".so", ".dylib", ".class", ".jar", ".wasm",
		// db / cache
		".db", ".sqlite", ".sqlite3", ".pyc":
		return true
	}
	return false
}

// IsBinaryBytes reports whether data must be stored as a binary asset rather
// than as text. It is the content-based counterpart to
// IsLikelyBinaryFilePath: the extension is only a hint, the bytes are the
// guarantee.
//
// A payload is text when it is valid UTF-8 and carries no NUL byte. Both
// conditions matter, for the same reason the runtime-local importer skips
// them (see daemon/local_skills.go): encoding/json rewrites every invalid
// UTF-8 byte to U+FFFD on the daemon/server hop, and the server-side write
// path strips every 0x00 via sanitizeNullBytes. A file that fails either
// check comes back different from what went in, so it has to travel as bytes.
//
// Valid UTF-8 without NUL is stored as text and still round-trips exactly:
// PostgreSQL TEXT and Go strings both hold the bytes verbatim.
func IsBinaryBytes(data []byte) bool {
	return !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0
}
