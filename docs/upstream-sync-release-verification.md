# Upstream-sync release: independent verification checklist (fork)

This checklist is the test-side procedure for verifying an upstream-sync +
`-fix.N` release card (e.g. DO-448, DO-486, DO-499). It is read-only against
the development branch: the tester never edits implementation code on it.
Everything below is checkable from the CLI; do not take delivery notes at
face value.

## 1. Mirror state (main / tags)

```bash
# main must be 0 ahead / 0 behind upstream's real head (pure mirror).
gh api repos/<owner>/multica/compare/multica-ai:main...<owner>:main --jq '{ahead_by,behind_by}'
gh api repos/multica-ai/multica/branches/main --jq '.commit.sha'

# The synced tag must point at the same SHA as upstream's tag.
gh api repos/multica-ai/multica/git/ref/tags/vX.Y.Z --jq '.object.sha'
gh api repos/<owner>/multica/git/ref/tags/vX.Y.Z --jq '.object.sha'

# Previously mirrored tags must not have moved; compare each against upstream.
```

`ahead_by: 0` proves no fork commit leaked into `main`. A non-zero
`behind_by` right after a sync usually means upstream advanced again; a
fast-forward push (`git push origin <upstream-head-sha>:refs/heads/main`)
repairs it only when `ahead_by` is 0.

## 2. dev merge structure

```bash
# The upstream tag merge must be a true merge commit (no squash/rewrite)...
git log -1 --format='%H %P %s' <merge-sha>   # second parent == upstream tag SHA
# ...and the pre-merge dev head must be an ancestor (all fork commits kept).
git merge-base --is-ancestor <old-dev-sha> <pr-head> && echo OK
```

## 3. Fork-owned migrations

- Convention (AGENTS.md): fork-owned migrations use the reserved `900000+`
  range, never "current upstream max + 1".
- `node scripts/check-migration-numbers.mjs --head HEAD` must exit 0
  (no collisions, no fork-range violations). On a fork checkout the script
  also fails any added migration below 900000; on upstream it stays lenient.
- `node --test scripts/check-migration-numbers.test.mjs` — the case using
  `git merge-tree --write-tree` requires git >= 2.38; on older git it fails
  for environment reasons. Confirm the same failure exists on the dev
  baseline before counting it against the PR.
- Fresh-database validation (strongest end-to-end evidence):

```bash
createdb multica_verify   # or psql equivalent
cd server
DATABASE_URL='postgres://multica:multica@localhost:5433/multica_verify?sslmode=disable' go run ./cmd/migrate up
# The fork migration (e.g. 900001_*) must apply LAST, after the highest
# upstream migration: 9xxxxx sorts after every 1..8xx upstream number.
```

- Go migration invariants:
  `go test ./internal/migrations/ -run 'TestMigrationNumericPrefixesAreUnique|TestMigrationFilesHaveMatchingDirections|TestMigrationsNoForeignKeysOrCascades'`

## 4. Fork feature regression set

Handler tests need a freshly migrated database (`DATABASE_URL` as above;
default points at the stale dev DB on :5432 and fails on missing columns —
that failure is environmental, not a regression; verify it also fails on
the dev baseline).

```bash
cd server
go build ./...                                            # compile gate
go test ./internal/integrations/infoflow/...              # infoflow channel
go test ./internal/handler/ -run 'Skillhub|SkillImport'   # skillhub.cn import
go test ./internal/handler/ -run 'TestParseSkillArchive'  # binary assets kept
go test ./internal/handler/ -run 'UploadLimit|FileUploadLimit'  # configurable upload limit
```

## 5. Release workflow gates (`.github/workflows/release.yml`)

- `release` job: no `repository_owner` gate on dev (fork must publish its
  own GitHub Release); GoReleaser args select `--skip=homebrew` off
  `multica-ai`.
- `desktop` job: writes a publish override config that `extends`
  `electron-builder.yml` with the fork owner/repo.
- `helm-chart` job: keeps `if: github.repository_owner == 'multica-ai'`.
- `promote` job: only for stable tags; `-fix.N` prereleases must not become
  Latest.
- A mirrored upstream tag (e.g. `v0.16.1`) carries upstream's workflow file,
  so on the fork its `release`/`desktop` jobs skip while the ungated docker
  jobs still publish `ghcr.io/<owner>/multica-*:vX.Y.Z`. That is expected;
  only `-fix.N` tags cut from dev produce fork Releases.

## 6. Merge + release execution (after a pass)

1. `gh pr view` → `mergeable: MERGEABLE`, `mergeStateStatus: CLEAN`. This
   fork runs no PR checks; the gate is the post-merge dev CI run.
2. Merge with a merge commit (no squash), then
   `git fetch origin dev && git merge-base --is-ancestor <pr-head> origin/dev`.
3. Tag from dev head: `git tag vX.Y.Z-fix.N origin/dev && git push origin vX.Y.Z-fix.N`.
4. Confirm the Release run started and that `release`/`desktop` jobs are
   queued/running (not skipped as on mirrored tags):

```bash
gh api repos/<owner>/multica/actions/runs --jq '.runs[] | select(.head_branch=="vX.Y.Z-fix.N") | .id' | head -1
gh api repos/<owner>/multica/actions/runs/<run-id>/jobs --jq '.jobs[] | .name + " | " + .status'
```

5. Release assets + `ghcr.io/<owner>/multica-{backend,web,collab}:vX.Y.Z-fix.N`
   multi-arch manifests are confirmed at the deploy step (CI takes ~1 h);
   a run that never produces them is a bounce-back to development (missing
   build pipeline), never a source build on the deploy host.

## 7. Failure classification

- Baseline comparison first: any test that fails identically on the dev
  baseline is pre-existing/environmental and goes to a separate card.
- CI red ≠ code regression: cancelled jobs that never started (zero steps,
  e.g. macOS runner starvation) and account billing/runner faults are
  platform issues; document them, don't bounce the PR for them.
- Scheduled workflow failures (spec drift, nightly CI) are unrelated to a
  sync PR; push-triggered runs on the touched refs are the signal.
