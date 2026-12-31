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

/** `owner/repo` whose raw scripts back the one-line install command. */
export function resolveInstallRepo(
  env: Record<string, string | undefined> | undefined = typeof process !==
    "undefined"
    ? process.env
    : undefined,
): string {
  const configured = env?.NEXT_PUBLIC_MULTICA_REPO?.trim();
  return configured && /^[\w.-]+\/[\w.-]+$/.test(configured)
    ? configured
    : DEFAULT_INSTALL_REPO;
}

/** Raw GitHub URL of an install script (install.sh / install.ps1). */
export function rawInstallScriptUrl(repo: string, script: string): string {
  return `https://raw.githubusercontent.com/${repo}/main/scripts/${script}`;
}

export interface CliInstallCommands {
  macosLinux: string;
  windows: string;
}

export function buildCliInstallCommands(
  repo: string = resolveInstallRepo(),
): CliInstallCommands {
  return {
    macosLinux: `curl -fsSL ${rawInstallScriptUrl(repo, "install.sh")} | bash`,
    windows: `irm ${rawInstallScriptUrl(repo, "install.ps1")} | iex`,
  };
}
