package execenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWorkspaceKeyInvariant is the acceptance test for DO-908 §9.5 invariant ③:
// a workspace key is sanitized to [A-Za-z0-9._-], a dirty key gets a stable
// ≥64-bit-entropy suffix, and the operation is idempotent. Corrupting the key
// flips IsValidWorkspaceKey from true to false.
func TestWorkspaceKeyInvariant(t *testing.T) {
	t.Run("clean key is kept verbatim", func(t *testing.T) {
		const clean = "Go-1.20_alpha"
		if !IsValidWorkspaceKey(clean) {
			t.Fatalf("IsValidWorkspaceKey(%q) = false, want true", clean)
		}
		got, changed := SanitizeWorkspaceKey(clean)
		if changed {
			t.Fatalf("SanitizeWorkspaceKey(%q) reported changed", clean)
		}
		if got != clean {
			t.Fatalf("SanitizeWorkspaceKey(%q) = %q, want unchanged", clean, got)
		}
	})

	t.Run("dirty key is sanitized and suffixed", func(t *testing.T) {
		const dirty = "sp ace/../key!?"
		if IsValidWorkspaceKey(dirty) {
			t.Fatalf("IsValidWorkspaceKey(%q) = true, want false (corruption detected)", dirty)
		}
		got, changed := SanitizeWorkspaceKey(dirty)
		if !changed {
			t.Fatalf("SanitizeWorkspaceKey(%q) did not report a change", dirty)
		}
		if !IsValidWorkspaceKey(got) {
			t.Fatalf("SanitizeWorkspaceKey(%q) = %q, which is not in the alphabet", dirty, got)
		}
		// The corruption must not leave a path separator: that is the one byte
		// that would let the key escape its directory. (A bare `.` is part of
		// the §9.5 alphabet and is not a separator.)
		if strings.ContainsAny(got, `/\`) {
			t.Fatalf("SanitizeWorkspaceKey(%q) = %q, still path-unsafe", dirty, got)
		}
		// The suffix must carry ≥64 bits (16 hex chars) of hash.
		parts := strings.Split(got, "-")
		if len(parts) < 2 || len(parts[len(parts)-1]) < 16 {
			t.Fatalf("SanitizeWorkspaceKey(%q) = %q, missing ≥64-bit hash suffix", dirty, got)
		}
	})

	t.Run("idempotent and stable", func(t *testing.T) {
		const dirty = "a b"
		first, _ := SanitizeWorkspaceKey(dirty)
		second, changed := SanitizeWorkspaceKey(first)
		if changed || second != first {
			t.Fatalf("re-sanitizing %q gave %q (changed=%v), want stable %q", first, second, changed, first)
		}
		// Two different dirty keys must not collide after sanitization.
		other, _ := SanitizeWorkspaceKey("a	b")
		if other == first {
			t.Fatalf("distinct raw keys collided after sanitization: %q", first)
		}
	})
}

// TestWorkspacePathInvariant is the acceptance test for DO-908 §9.5 invariant ②:
// a workspace path must stay inside the workspaces root; a `..` escape and a
// symlink escape are both detected.
func TestWorkspacePathInvariant(t *testing.T) {
	t.Run("inside path passes", func(t *testing.T) {
		root := t.TempDir()
		inside := filepath.Join(root, "workspace", "task")
		if err := os.MkdirAll(inside, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := ValidatePathWithinRoot(root, inside); err != nil {
			t.Fatalf("ValidatePathWithinRoot(%q, %q) = %v, want nil", root, inside, err)
		}
	})

	t.Run("dot-dot escape is refused", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "root")
		escaped := filepath.Join(root, "..", "outside")
		if err := ValidatePathWithinRoot(root, escaped); err == nil {
			t.Fatalf("ValidatePathWithinRoot(%q, %q) = nil, want escape error", root, escaped)
		}
	})

	t.Run("symlink escape is refused", func(t *testing.T) {
		base := t.TempDir()
		root := filepath.Join(base, "root")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(base, "outside")
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "escape")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if err := ValidatePathWithinRoot(root, link); err == nil {
			t.Fatalf("ValidatePathWithinRoot(%q, %q) = nil, want symlink escape error", root, link)
		}
	})
}

// TestWorkspacePathInvariantFalseEscapeWhenPathUnresolved is the DO-908
// regression test for the blocking false-positive TO found: when the root is a
// symlink (on Windows, a junction) but the in-root path contains a component
// that does not exist yet, resolving only the root and comparing the path's
// original spelling read a legal child as an escape. Both sides must resolve
// their longest existing prefix and re-attach the tail lexically.
func TestWorkspacePathInvariantFalseEscapeWhenPathUnresolved(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(base, "linked")
	if err := os.Symlink(real, linked); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	// path is inside linked, but the tail components do not exist yet, so only
	// the linked prefix is resolvable — the rest must be re-attached lexically.
	inside := filepath.Join(linked, "workspace-ws", "task-not-created-yet", "workdir")
	if err := ValidatePathWithinRoot(linked, inside); err != nil {
		t.Fatalf("FALSE ESCAPE: in-root path %q refused: %v", inside, err)
	}
}

// TestCwdInvariant is the acceptance test for DO-908 §9.5 invariant ①: the
// agent's cwd must equal or sit inside its workspace path; a cwd outside it is
// refused.
func TestCwdInvariant(t *testing.T) {
	t.Run("cwd inside workspace passes", func(t *testing.T) {
		workspace := t.TempDir()
		cwd := filepath.Join(workspace, "workdir")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := ValidateCwdWithinWorkspace(workspace, cwd); err != nil {
			t.Fatalf("ValidateCwdWithinWorkspace(%q, %q) = %v, want nil", workspace, cwd, err)
		}
		if err := ValidateCwdWithinWorkspace(workspace, workspace); err != nil {
			t.Fatalf("ValidateCwdWithinWorkspace(%q, %q) = %v, want nil", workspace, workspace, err)
		}
	})

	t.Run("cwd outside workspace is refused", func(t *testing.T) {
		workspace := filepath.Join(t.TempDir(), "workspace")
		if err := os.MkdirAll(workspace, 0o755); err != nil {
			t.Fatal(err)
		}
		cwd := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := ValidateCwdWithinWorkspace(workspace, cwd); err == nil {
			t.Fatalf("ValidateCwdWithinWorkspace(%q, %q) = nil, want escape error", workspace, cwd)
		}
	})
}
