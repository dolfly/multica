package repocache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// gitAuthFailureOutput is what `git clone --bare` prints when the daemon has
// no credential and cannot prompt: the exact shape reported for
// `multica repo checkout https://github.com/dolfly/smartping` (DO-279).
const gitAuthFailureOutput = `Cloning into bare repository '/home/dolfly/multica_workspaces/.repos/85201b73/smartping-1a2b3c.git'...
fatal: could not read Username for 'https://github.com': terminal prompts disabled`

// barePromptMarkers are the fragments that must never be the user's only
// information: they describe a prompt the user never saw and cannot answer.
var barePromptMarkers = []string{"terminal prompts disabled", "could not read Username"}

func TestRepoSyncErrorAuthFailureIsActionable(t *testing.T) {
	t.Parallel()

	const repoURL = "https://github.com/dolfly/smartping"
	err := &RepoSyncError{
		URL:    repoURL,
		Step:   SyncStepClone,
		Output: gitAuthFailureOutput,
		Err:    errors.New("exit status 128"),
	}

	got := err.Error()
	for _, want := range []string{
		repoURL,                          // which URL
		"dolfly/smartping",               // which repository
		"git clone --bare failed",        // which step
		"gh repo clone dolfly/smartping", // copy-paste workaround
		"multica repo checkout " + repoURL,
		"MULTICA_TASK_WORKSPACES_ROOT",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("error message must contain %q:\n%s", want, got)
		}
	}
	for _, marker := range barePromptMarkers {
		if strings.Contains(strings.ToLower(got), marker) {
			t.Errorf("error message must not pass git's bare prompt complaint through as the explanation:\n%s", got)
		}
	}
}

func TestRepoSyncErrorFetchFailureNamesRepository(t *testing.T) {
	t.Parallel()

	// A fetch only sees the bare path, so the URL arrives via withRepoURL.
	const repoURL = "https://github.com/dolfly/smartping"
	err := withRepoURL(&RepoSyncError{
		Step:   SyncStepFetch,
		Output: gitAuthFailureOutput,
		Err:    errors.New("exit status 128"),
	}, repoURL)

	got := err.Error()
	for _, want := range []string{
		"git fetch failed for dolfly/smartping (" + repoURL + ")",
		"gh repo clone dolfly/smartping",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("error message must contain %q:\n%s", want, got)
		}
	}
	for _, marker := range barePromptMarkers {
		if strings.Contains(strings.ToLower(got), marker) {
			t.Errorf("error message must not contain %q:\n%s", marker, got)
		}
	}
}

func TestRepoSyncErrorKeepsNonAuthOutputAsDetail(t *testing.T) {
	t.Parallel()

	const repoURL = "https://github.com/dolfly/missing-repo"
	err := &RepoSyncError{
		URL:    repoURL,
		Step:   SyncStepClone,
		Output: "fatal: repository 'https://github.com/dolfly/missing-repo/' not found",
		Err:    errors.New("exit status 128"),
	}

	got := err.Error()
	for _, want := range []string{
		"git output: fatal: repository", // the detail the user needs
		"gh repo clone dolfly/missing-repo",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("error message must contain %q:\n%s", want, got)
		}
	}
}

func TestRepoSyncErrorWithoutURLOmitsRepoCommands(t *testing.T) {
	t.Parallel()

	got := (&RepoSyncError{Step: SyncStepFetch, Err: errors.New("exit status 1")}).Error()
	if strings.Contains(got, "multica repo checkout \n") || strings.HasSuffix(got, "multica repo checkout ") {
		t.Errorf("error message must not print an empty checkout command:\n%s", got)
	}
	if !strings.Contains(got, "git fetch failed") {
		t.Errorf("error message must name the failed step:\n%s", got)
	}
}

func TestGitCloneBareFailureReturnsRepoSyncError(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing-repo")
	dest := filepath.Join(t.TempDir(), "cache.git")

	err := gitCloneBareContext(context.Background(), missing, dest)
	var syncErr *RepoSyncError
	if !errors.As(err, &syncErr) {
		t.Fatalf("clone failure must be a *RepoSyncError, got %T: %v", err, err)
	}
	if syncErr.URL != missing || syncErr.Step != SyncStepClone {
		t.Errorf("sync error = %+v, want URL %q step %q", syncErr, missing, SyncStepClone)
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Errorf("failed clone must remove the partial cache at %s (stat err %v)", dest, statErr)
	}
	if !strings.Contains(syncErr.Error(), "gh repo clone") && !strings.Contains(syncErr.Error(), "do this next") {
		t.Errorf("clone failure must carry a copy-paste next step:\n%s", syncErr.Error())
	}
}

// writeFakeGit puts a `git` shim first on PATH so a test can drive the real
// clone path through a deterministic remote failure, with no network and no
// dependence on the host's credential state.
func writeFakeGit(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake git shim is a POSIX shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSyncContextAuthFailureIsActionable(t *testing.T) {
	// Not parallel: writeFakeGit mutates process-wide PATH.
	writeFakeGit(t, "cat >&2 <<'MSG'\n"+gitAuthFailureOutput+"\nMSG\nexit 128\n")

	const repoURL = "https://github.com/dolfly/smartping"
	cache := New(t.TempDir(), testLogger())

	err := cache.Sync("ws", []RepoInfo{{URL: repoURL}})
	if err == nil {
		t.Fatal("Sync must report the clone failure")
	}
	var syncErr *RepoSyncError
	if !errors.As(err, &syncErr) {
		t.Fatalf("Sync error must be a *RepoSyncError, got %T: %v", err, err)
	}

	got := err.Error()
	for _, want := range []string{
		repoURL,
		"git clone --bare failed for dolfly/smartping",
		"gh repo clone dolfly/smartping",
		"multica repo checkout " + repoURL,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Sync error must contain %q:\n%s", want, got)
		}
	}
	for _, marker := range barePromptMarkers {
		if strings.Contains(strings.ToLower(got), marker) {
			t.Errorf("Sync error must not surface git's bare prompt complaint:\n%s", got)
		}
	}
}

func TestRepoDisplayName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		url  string
		want string
	}{
		{"https://github.com/dolfly/smartping", "dolfly/smartping"},
		{"https://github.com/dolfly/smartping.git", "dolfly/smartping"},
		{"git@github.com:dolfly/smartping.git", "dolfly/smartping"},
		{"ssh://git@devops.example.com:2222/team/app.git", "team/app"},
		{"https://devops.example.com/team/_git/app", "team/_git/app"},
		{"/srv/git/app.git", ""},
	} {
		if got := repoDisplayName(tc.url); got != tc.want {
			t.Errorf("repoDisplayName(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestWithRepoURL(t *testing.T) {
	t.Parallel()

	const repoURL = "https://github.com/dolfly/smartping"
	fetchErr := &RepoSyncError{Step: SyncStepFetch, Err: errors.New("exit status 128")}

	got := withRepoURL(fetchErr, repoURL)
	if got.(*RepoSyncError).URL != repoURL {
		t.Errorf("withRepoURL must name the repository, got %+v", got)
	}
	if fetchErr.URL != "" {
		t.Error("withRepoURL must not mutate the error it was given")
	}

	// A clone already knows its URL; a non-sync error passes through untouched.
	if cloneErr := withRepoURL(&RepoSyncError{URL: repoURL, Step: SyncStepClone}, "other"); cloneErr.(*RepoSyncError).URL != repoURL {
		t.Errorf("withRepoURL must keep a known URL, got %+v", cloneErr)
	}
	plain := errors.New("boom")
	if withRepoURL(plain, repoURL) != plain {
		t.Error("withRepoURL must pass non-sync errors through unchanged")
	}
}
