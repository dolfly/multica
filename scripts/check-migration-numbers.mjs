#!/usr/bin/env node
// Fails when a branch adds a migration whose numeric prefix is already taken
// on the base branch, or by another migration the same branch adds.
//
// TestMigrationNumericPrefixesAreUnique checks the same rule, but a PR's CI
// runs it only against the main of the moment it was pushed. When main later
// gains a migration with the same number there is no textual conflict, the
// PR stays green, and merging it turns main red (MUL-9832). So run this
// against a freshly fetched main right before merging. The migration-numbers
// workflow also re-runs it for every open PR whenever main gains a migration
// and posts the result as a commit status on each PR head.
//
// The check models the merge result: the base's migrations, minus the ones
// the branch deleted since it forked, plus the ones it added.
//
// When the checkout's origin is not multica-ai/multica (i.e. a fork), the
// check additionally requires every added migration to use the reserved
// 900000+ range, so fork-owned migrations can never collide with the shared
// upstream integer sequence (DO-499).
//
// Usage:
//   git fetch origin main
//   node scripts/check-migration-numbers.mjs [--base origin/main] [--head HEAD] [--json]
//
// Exit codes: 0 no collision, 1 collision, 2 the check could not run.

import { execFileSync } from "node:child_process";
import { pathToFileURL } from "node:url";

const MIGRATIONS_DIR = "server/migrations";
// Mirrors firstUniqueMigrationNumber in migrations_lint_test.go: earlier
// numbers carry historical duplicates.
const FIRST_UNIQUE_MIGRATION_NUMBER = 129;

// Fork-owned migrations live in this reserved range so they can never collide
// with the shared upstream integer sequence (DO-499). Upstream keeps adding
// migrations in the 8xx range; a fork migration numbered "current upstream
// max + 1" always lags behind and collides again on the next sync, so forks
// must use 900000+ instead. Mirrors the convention documented in AGENTS.md.
const FORK_MIGRATION_MIN_NUMBER = 900000;

export function migrationNumber(stem) {
  const match = /^(\d+)_/.exec(stem);
  return match ? Number(match[1]) : null;
}

// Each argument is the list of migration stems (file names without
// `.up.sql`) present at that commit.
export function findMigrationCollisions({ base, head, mergeBase }) {
  const headStems = new Set(head);
  const mergeBaseStems = new Set(mergeBase);
  const added = [...headStems].filter((stem) => !mergeBaseStems.has(stem)).sort();
  const addedStems = new Set(added);
  const deleted = new Set([...mergeBaseStems].filter((stem) => !headStems.has(stem)));
  const merged = new Set([...base.filter((stem) => !deleted.has(stem)), ...added]);

  const stemsByNumber = new Map();
  for (const stem of merged) {
    const number = migrationNumber(stem);
    if (number === null) continue;
    stemsByNumber.set(number, [...(stemsByNumber.get(number) ?? []), stem]);
  }

  const collisions = [];
  for (const stem of added) {
    const number = migrationNumber(stem);
    if (number === null || number < FIRST_UNIQUE_MIGRATION_NUMBER) continue;
    const others = stemsByNumber.get(number).filter((other) => other !== stem);
    if (others.length === 0) continue;
    collisions.push({
      stem,
      number,
      conflictsWith: others.sort().map((other) => ({ stem: other, addedByHead: addedStems.has(other) })),
    });
  }

  let next = Math.max(0, ...stemsByNumber.keys());
  for (const collision of collisions) collision.suggestedNumber = ++next;

  return { added, collisions };
}

// Fork branches must number their own migrations in the reserved 900000+ range.
// A low number that upstream already took is a collision (reported by
// findMigrationCollisions); this targets the silent case of a free-but-low
// number, which would pass today and collide on the next upstream sync.
export function findForkLowNumberViolations({ base, added }) {
  const baseNumbers = new Set(base.map(migrationNumber).filter((n) => n !== null));
  const violations = [];
  for (const stem of added) {
    const number = migrationNumber(stem);
    if (number === null || number < FIRST_UNIQUE_MIGRATION_NUMBER) continue;
    if (number >= FORK_MIGRATION_MIN_NUMBER) continue;
    if (baseNumbers.has(number)) continue;
    violations.push({ stem, number });
  }
  return violations;
}

export function checkRefs({ base, head, cwd }) {
  const git = (...args) => execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
  const stemsAt = (ref) =>
    git("ls-tree", "--name-only", ref, "--", `${MIGRATIONS_DIR}/`)
      .split("\n")
      .filter((path) => path.endsWith(".up.sql"))
      .map((path) => path.slice(MIGRATIONS_DIR.length + 1, -".up.sql".length));
  const mergeBase = git("merge-base", base, head).trim();
  const baseStems = stemsAt(base);
  const { added, collisions } = findMigrationCollisions({
    base: baseStems,
    head: stemsAt(head),
    mergeBase: stemsAt(mergeBase),
  });
  const forkViolations = isForkCheckout(cwd) ? findForkLowNumberViolations({ base: baseStems, added }) : [];
  return { added, collisions, forkViolations };
}

// The fork rule only applies when origin is not the upstream multica-ai/multica
// repository; upstream keeps numbering its own migrations in the shared range.
export function isForkCheckout(cwd) {
  const git = (...args) => execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
  try {
    const url = git("remote", "get-url", "origin").trim().toLowerCase();
    return !url.includes("multica-ai/multica");
  } catch {
    return false;
  }
}

// Leaves out the suggested number on purpose: it moves with every migration
// main gains, and the open-PR sweep reposts a status only when this text
// changes.
export function summarize(collisions, baseLabel) {
  if (collisions.length === 0) return `Migration numbers are free on ${baseLabel}`;
  const numbers = [...new Set(collisions.map((collision) => collision.number))];
  const verb = numbers.length === 1 ? "is" : "are";
  return `Migration ${numbers.join(", ")} ${verb} already taken; renumber above the highest on ${baseLabel}`;
}

export function summarizeForkViolations(violations, baseLabel) {
  const numbers = [...new Set(violations.map((violation) => violation.number))];
  return `Fork migration ${numbers.join(", ")} below the reserved ${FORK_MIGRATION_MIN_NUMBER}+ range on ${baseLabel}`;
}

export function combinedSummary(collisions, forkViolations, baseLabel) {
  if (collisions.length > 0) return summarize(collisions, baseLabel);
  if (forkViolations.length > 0) return summarizeForkViolations(forkViolations, baseLabel);
  return `Migration numbers are free on ${baseLabel}`;
}

function main(argv) {
  const base = readFlag(argv, "--base") ?? "origin/main";
  const head = readFlag(argv, "--head") ?? "HEAD";
  const json = argv.includes("--json");

  let result;
  try {
    result = checkRefs({ base, head });
  } catch (error) {
    console.error(`Could not compare migrations between ${base} and ${head}: ${error.stderr?.trim() || error.message}`);
    return 2;
  }
  const { added, collisions, forkViolations } = result;

  if (json) {
    console.log(
      JSON.stringify({
        base,
        head,
        added,
        collisions,
        forkViolations,
        summary: combinedSummary(collisions, forkViolations, base),
      }),
    );
    return collisions.length === 0 && forkViolations.length === 0 ? 0 : 1;
  }

  if (added.length === 0) {
    console.log(`No migrations added against ${base}.`);
    return 0;
  }

  let failed = false;
  if (collisions.length > 0) {
    failed = true;
    for (const { stem, number, conflictsWith, suggestedNumber } of collisions) {
      const owners = conflictsWith
        .map((other) => (other.addedByHead ? `${other.stem} (also added here)` : other.stem))
        .join(", ");
      const message = `${stem} uses migration number ${number}, already taken by ${owners}; renumber it to ${suggestedNumber}`;
      console.log(process.env.GITHUB_ACTIONS ? `::error file=${MIGRATIONS_DIR}/${stem}.up.sql::${message}` : `  ${message}`);
    }
  }
  if (forkViolations.length > 0) {
    failed = true;
    for (const { stem, number } of forkViolations) {
      const message = `${stem} uses fork migration number ${number}, below the reserved ${FORK_MIGRATION_MIN_NUMBER}+ range; renumber it to ${FORK_MIGRATION_MIN_NUMBER}+`;
      console.log(process.env.GITHUB_ACTIONS ? `::error file=${MIGRATIONS_DIR}/${stem}.up.sql::${message}` : `  ${message}`);
    }
  }

  if (!failed) {
    console.log(`${added.length} added migration(s) have numbers that are free on ${base}.`);
    return 0;
  }

  const counts = [
    collisions.length > 0 ? `${collisions.length} migration number(s) collide with ${base}` : null,
    forkViolations.length > 0
      ? `${forkViolations.length} fork migration number(s) are below the reserved ${FORK_MIGRATION_MIN_NUMBER}+ range`
      : null,
  ].filter(Boolean);
  console.error(
    [
      "",
      `${counts.join("; ")}.`,
      "Rename both the .up.sql and .down.sql files (and any references to the",
      "version, such as concurrent index cleanups in server/cmd/migrate/main.go),",
      "then fetch main again and rerun this check before merging.",
    ].join("\n"),
  );
  return 1;
}

function readFlag(argv, name) {
  const i = argv.indexOf(name);
  return i !== -1 && argv[i + 1] ? argv[i + 1] : undefined;
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exit(main(process.argv.slice(2)));
}
