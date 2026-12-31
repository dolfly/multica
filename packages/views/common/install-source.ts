/**
 * Source of the one-line CLI install command shown across the product
 * surfaces (runtimes "add computer" dialog, onboarding CLI card, and the
 * landing download/cli pages).
 *
 * The install scripts and the command share one repo. Defaults to the fork
 * (`dolfly/multica`) so a self-hosted deploy installs its own published CLI
 * rather than the official upstream. The web app overrides it at build time
 * via `NEXT_PUBLIC_MULTICA_REPO`; the desktop app ships the fork default.
 */

export const DEFAULT_INSTALL_REPO = "dolfly/multica";

/**
 * Branch whose `scripts/` back the one-line install command. The fork
 * convention keeps `main` as an exact upstream mirror that never receives fork
 * changes; fork fixes land on `dev`, so the command must pull the scripts from
 * `dev` — `main` would still serve the upstream installer that downloads the
 * official CLI.
 */
export const DEFAULT_INSTALL_BRANCH = "dev";

const REPO_PATTERN = /^[\w.-]+\/[\w.-]+$/;
const BRANCH_PATTERN = /^[\w./-]+$/;

/** `owner/repo` whose raw scripts back the one-line install command. */
export function resolveInstallRepo(
  env: Record<string, string | undefined> | undefined = typeof process !==
    "undefined"
    ? process.env
    : undefined,
): string {
  const configured = env?.NEXT_PUBLIC_MULTICA_REPO?.trim();
  return configured && REPO_PATTERN.test(configured)
    ? configured
    : DEFAULT_INSTALL_REPO;
}

/** Git branch whose `scripts/` back the one-line install command. */
export function resolveInstallBranch(
  env: Record<string, string | undefined> | undefined = typeof process !==
    "undefined"
    ? process.env
    : undefined,
): string {
  const configured = env?.NEXT_PUBLIC_MULTICA_REPO_BRANCH?.trim();
  return configured &&
    BRANCH_PATTERN.test(configured) &&
    !configured.includes("..")
    ? configured
    : DEFAULT_INSTALL_BRANCH;
}

/** Raw GitHub URL of an install script (install.sh / install.ps1). */
export function rawInstallScriptUrl(
  repo: string,
  script: string,
  branch: string = DEFAULT_INSTALL_BRANCH,
): string {
  return `https://raw.githubusercontent.com/${repo}/${branch}/scripts/${script}`;
}

export interface CliInstallCommands {
  macosLinux: string;
  windows: string;
  homebrew: string;
}

export function buildCliInstallCommands(
  repo: string = resolveInstallRepo(),
  branch: string = resolveInstallBranch(),
): CliInstallCommands {
  // The Homebrew tap owner is the repo owner (`dolfly` for `dolfly/multica`),
  // so the tap formula tracks the same fork as the scripts and release binaries.
  const owner = repo.split("/")[0];
  return {
    macosLinux: `curl -fsSL ${rawInstallScriptUrl(repo, "install.sh", branch)} | bash`,
    windows: `irm ${rawInstallScriptUrl(repo, "install.ps1", branch)} | iex`,
    homebrew: `brew install ${owner}/tap/multica`,
  };
}
