package execenv

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/multica-ai/multica/server/internal/util"
)

// The three §9.5 path-safety invariants (DO-908, taken from Symphony's SPEC
// §9 Workspace Management and landed as queryable, assertable functions):
//
//	① the agent runs only under its per-issue workspace path (cwd containment);
//	② the workspace path stays inside the workspaces root (no `..`/symlink
//	  escape);
//	③ the workspace key is sanitized to [A-Za-z0-9._-], with a stable,
//	  ≥64-bit-entropy hash suffix appended when it had to change.
//
// Each invariant is a pure function here so tests can assert the passing shape
// and deliberately corrupt it to prove the check catches the break.

// workspaceKeyHashBytes is how many SHA-256 bytes form the stable suffix
// appended when a workspace key is sanitized. 8 bytes = 64 bits of entropy,
// meeting §9.5's "≥64 位熵" floor without an unwieldy path segment.
const workspaceKeyHashBytes = 8

// workspaceKeyAllowed reports whether r is in the §9.5 key alphabet
// [A-Za-z0-9._-]. Case is preserved: the alphabet is not lowercased.
func workspaceKeyAllowed(r rune) bool {
	switch {
	case r >= 'A' && r <= 'Z':
		return true
	case r >= 'a' && r <= 'z':
		return true
	case r >= '0' && r <= '9':
		return true
	case r == '.', r == '_', r == '-':
		return true
	default:
		return false
	}
}

// IsValidWorkspaceKey reports whether key consists entirely of the §9.5
// alphabet and therefore needs no sanitization. It is the query form of
// invariant ③: assert it on a clean key, then corrupt the key to see it fail.
func IsValidWorkspaceKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if !workspaceKeyAllowed(r) {
			return false
		}
	}
	return true
}

// SanitizeWorkspaceKey implements §9.5 invariant ③. It replaces every byte
// outside [A-Za-z0-9._-] with '_', and when the key changed appends a stable
// hash suffix ("-" + 16 hex chars derived from the ORIGINAL key) so two raw
// keys that sanitize to the same string stay distinct. Idempotent: sanitizing
// an already-clean key (or the sanitized result) returns it unchanged.
//
// The second return reports whether sanitization changed the key — the signal
// the suffix was appended on.
func SanitizeWorkspaceKey(key string) (string, bool) {
	var b strings.Builder
	b.Grow(len(key))
	changed := false
	for _, r := range key {
		if workspaceKeyAllowed(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
			changed = true
		}
	}
	sanitized := b.String()
	if !changed {
		return sanitized, false
	}
	sum := sha256.Sum256([]byte(key))
	return sanitized + "-" + hex.EncodeToString(sum[:workspaceKeyHashBytes]), true
}

// ValidatePathWithinRoot implements §9.5 invariant ②. It absolutizes root and
// path, resolves symlinks where the filesystem can (so an escape through a
// symlinked root or component cannot slip the lexical check), and refuses any
// path that is not lexically inside root.
func ValidatePathWithinRoot(root, path string) error {
	root = strings.TrimSpace(root)
	path = strings.TrimSpace(path)
	if root == "" {
		return errors.New("execenv: workspace root is empty")
	}
	if path == "" {
		return errors.New("execenv: path is empty")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("execenv: absolutize workspace root %q: %w", root, err)
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("execenv: absolutize path %q: %w", path, err)
	}
	// Resolve both sides the SAME way: follow symlinks (and, on Windows,
	// junctions and 8.3 short names) along the longest existing prefix and
	// re-attach any not-yet-created tail lexically. Resolving root and path
	// independently — resolving one side and keeping the other's spelling —
	// makes a legal in-root path (through a symlinked/junction root with a
	// component that does not exist yet) read as an escape. A side the kernel
	// cannot place (util.ErrUnresolvablePath) must fail closed: "cannot say
	// where it opens" is not "opens where the string says".
	rootResolved, err := util.ResolveSymlinksBestEffort(rootAbs)
	if err != nil {
		return fmt.Errorf("execenv: resolve workspace root %q: %w", root, err)
	}
	pathResolved, err := util.ResolveSymlinksBestEffort(pathAbs)
	if err != nil {
		return fmt.Errorf("execenv: resolve path %q: %w", path, err)
	}
	rel, err := filepath.Rel(rootResolved, pathResolved)
	if err != nil {
		return fmt.Errorf("execenv: relate %q to workspace root %q: %w", pathResolved, rootResolved, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("execenv: path %q escapes workspace root %q", path, root)
	}
	return nil
}

// ValidateCwdWithinWorkspace implements §9.5 invariant ①. The agent's working
// directory must equal its workspace path or live strictly inside it; anything
// outside is refused before the agent starts rather than discovered inside the
// run.
func ValidateCwdWithinWorkspace(workspacePath, cwd string) error {
	workspacePath = strings.TrimSpace(workspacePath)
	cwd = strings.TrimSpace(cwd)
	if workspacePath == "" {
		return errors.New("execenv: workspace path is empty")
	}
	if cwd == "" {
		return errors.New("execenv: cwd is empty")
	}
	return ValidatePathWithinRoot(workspacePath, cwd)
}
