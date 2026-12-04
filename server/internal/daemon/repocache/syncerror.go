package repocache

import (
	"errors"
	"fmt"
	"strings"

	"github.com/multica-ai/multica/server/pkg/redact"
)

// Steps a repository sync can fail at, phrased as the git command the daemon
// runs so the message names the step the user has to work around.
const (
	SyncStepClone = "clone --bare"
	SyncStepFetch = "fetch"
)

// RepoSyncError reports a failed clone or fetch of a workspace repository in
// terms the user can act on: which repository, which URL, which step failed,
// and at least one command to copy.
//
// Git's own output is deliberately not passed through as the whole message. A
// daemon runs with GIT_TERMINAL_PROMPT=0 and GCM_INTERACTIVE=never (see
// gitEnv), so an unauthenticated clone ends in
//
//	fatal: could not read Username for 'https://github.com': terminal prompts disabled
//
// which names no repository, no fix and no command, and reads as if the user
// could have typed something at a prompt that never existed. Authentication
// failures therefore get an explanation plus copy-paste commands, and only
// non-authentication failures keep git's output as detail.
type RepoSyncError struct {
	// URL is the registered remote URL of the repository.
	URL string
	// Step is the git command that failed: SyncStepClone or SyncStepFetch.
	Step string
	// Output is git's combined output for the failed command, if any.
	Output string
	// Err is the underlying failure, usually an *exec.ExitError.
	Err error
}

func (e *RepoSyncError) Error() string {
	kind := classifyGitFailure(e.Output, e.Err)

	var b strings.Builder
	if name := repoDisplayName(e.URL); name != "" {
		fmt.Fprintf(&b, "git %s failed for %s (%s)", e.Step, name, e.URL)
	} else {
		fmt.Fprintf(&b, "git %s failed", e.Step)
	}

	switch kind {
	case gitFailureAuth:
		b.WriteString("\n\ncause: git could not authenticate with the remote host. The daemon has no usable credential for it and runs without a terminal, " +
			"so git cannot ask for a username or password and stopped before transferring anything.")
	case gitFailureAccess:
		b.WriteString("\n\ncause: git could not read the repository. A private repository answers exactly like a missing one, " +
			"so this is either a wrong URL or a credential without access to it.")
	default:
		if out := strings.TrimSpace(redact.Text(e.Output)); out != "" {
			fmt.Fprintf(&b, "\n\ngit output: %s", out)
		}
	}

	b.WriteString("\n\ndo this next (copy-paste any one):")
	if name := repoDisplayName(e.URL); name != "" {
		fmt.Fprintf(&b, "\n  gh repo clone %s", name)
	}
	b.WriteString("\n  ls -d \"$MULTICA_TASK_WORKSPACES_ROOT\"/*/*/*/" + repoDirName(e.URL))
	if e.URL != "" {
		fmt.Fprintf(&b, "\n  multica repo checkout %s", e.URL)
	}
	b.WriteString("\n\nThe ls line lists another run's checkout of this repository, which you can read from directly.")
	if e.URL != "" {
		b.WriteString(" The multica line works again once the user running the daemon has a GitHub credential (`gh auth login`).")
	}
	return b.String()
}

func (e *RepoSyncError) Unwrap() error { return e.Err }

// withRepoURL attaches the registered repository URL to a sync error that does
// not carry one yet: a fetch only ever sees the local bare path.
func withRepoURL(err error, repoURL string) error {
	var syncErr *RepoSyncError
	if errors.As(err, &syncErr) {
		return syncErr.withURL(repoURL)
	}
	return err
}

// withURL returns a copy of e that names repoURL, or e itself when it already
// knows the URL or has none to learn.
func (e *RepoSyncError) withURL(repoURL string) *RepoSyncError {
	if e.URL != "" || repoURL == "" {
		return e
	}
	clone := *e
	clone.URL = repoURL
	return &clone
}

// gitFailureKind classifies a git failure by what the user has to do about it.
type gitFailureKind int

const (
	gitFailureUnknown gitFailureKind = iota
	gitFailureAuth
	gitFailureAccess
)

// Markers git prints for a missing or unusable credential. Lowercased before
// matching, so the case of git's own wording does not matter.
var gitAuthFailureMarkers = []string{
	"could not read username",
	"could not read password",
	"terminal prompts disabled",
	"authentication failed",
	"invalid username or password",
	"permission denied (publickey)",
	"host key verification failed",
	"ssh_askpass",
	"gcm_interactive",
	"git credential manager",
}

// Markers for a repository git refused to serve. GitHub answers a private
// repository the same way it answers a nonexistent one, so this class needs
// the same credential guidance as an outright authentication failure.
var gitAccessFailureMarkers = []string{
	"repository not found",
	"does not exist or you do not have access",
	"returned error: 401",
	"returned error: 403",
	"not authorized",
}

func classifyGitFailure(output string, err error) gitFailureKind {
	haystack := strings.ToLower(output)
	if err != nil {
		haystack += "\n" + strings.ToLower(err.Error())
	}
	for _, marker := range gitAuthFailureMarkers {
		if strings.Contains(haystack, marker) {
			return gitFailureAuth
		}
	}
	for _, marker := range gitAccessFailureMarkers {
		if strings.Contains(haystack, marker) {
			return gitFailureAccess
		}
	}
	return gitFailureUnknown
}

// repoDisplayName shortens a remote URL to the "owner/repo" form a user
// recognizes, dropping the scheme, host and .git suffix. It returns "" for a
// local path or any other input it cannot split, which callers read as "this
// repository has no remote name to print".
func repoDisplayName(repoURL string) string {
	host, path := splitHostAndPath(repoURL)
	if host == "" {
		return ""
	}
	if path = strings.TrimSuffix(path, ".git"); path == "" {
		return host
	}
	return path
}

// repoDirName is the leaf directory name a checkout of this repository gets,
// used to build the read-only reuse command.
func repoDirName(repoURL string) string {
	name := repoDisplayName(repoURL)
	if name == "" {
		return "*"
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name
}
