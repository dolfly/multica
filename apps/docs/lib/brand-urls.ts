import { normalizeOrigin, resolveSiteOrigin } from "./origin";

// Build-time brand URL configuration for the docs content. The docs MDX is
// compiled to static HTML (fumadocs-mdx at install time), so links to the
// upstream brand (multica.ai / multica-ai/multica) are rewritten to the fork's
// own endpoints while compiling. Every value is overridable via environment
// variables read at build time (set as Docker build args in the release
// pipeline). This module is loaded by source.config.ts during MDX compilation,
// so it only uses relative imports (no `@/` alias).

// The GitHub repo the docs should reference: issue links, `blob/main/...`
// file links, releases, and install scripts. Self-hosted forks point this at
// their own repo. The main repo is the only one forked — `multica-themes`,
// `multica-cli` and `dsh-multica-runtime` stay upstream and are intentionally
// NOT rewritten.
const DEFAULT_GITHUB_REPO = "dolfly/multica";

function resolveGithubRepo(): string {
  const configured = process.env.DOCS_GITHUB_REPO?.trim();
  if (!configured) return DEFAULT_GITHUB_REPO;
  return /^[\w.-]+\/[\w.-]+$/.test(configured) ? configured : DEFAULT_GITHUB_REPO;
}

function resolveApiOrigin(): string {
  const configured = process.env.DOCS_API_ORIGIN?.trim();
  if (configured) {
    const normalized = normalizeOrigin(configured);
    if (normalized) return normalized;
  }
  // Self-hosted: the API is served from the same origin as the site, so an
  // api.multica.ai link should land on the deployment's own origin.
  if (process.env.DOCS_SITE_ORIGIN?.trim()) return resolveSiteOrigin();
  return "https://api.multica.ai";
}

export const SITE_ORIGIN = resolveSiteOrigin();
export const GITHUB_REPO = resolveGithubRepo();
export const GITHUB_ORIGIN = `https://github.com/${GITHUB_REPO}`;
export const RAW_GITHUB_ORIGIN = `https://raw.githubusercontent.com/${GITHUB_REPO}`;
export const API_ORIGIN = resolveApiOrigin();

type Rewrite = [RegExp, string];

function buildRewrites(): Rewrite[] {
  return [
    // www first, so https://www.multica.ai isn't half-rewritten to
    // `https://www.<origin>` by the bare form.
    [/\bhttps?:\/\/www\.multica\.ai\b/gi, SITE_ORIGIN],
    [/\bhttps?:\/\/multica\.ai\b/gi, SITE_ORIGIN],
    // The main repo only — a negative lookahead keeps `multica-themes`,
    // `multica-cli`, `multica-runtime`, etc. pointing upstream.
    [/https?:\/\/github\.com\/multica-ai\/multica(?![-a-zA-Z0-9])/gi, GITHUB_ORIGIN],
    [/https?:\/\/raw\.githubusercontent\.com\/multica-ai\/multica(?![-a-zA-Z0-9])/gi, RAW_GITHUB_ORIGIN],
    // Install scripts live on `dev`: the fork keeps `main` as an exact
    // upstream mirror that never receives fork changes, so a
    // `main/scripts/install.*` URL still serves the upstream script (which
    // downloads the official CLI). Rewrite raw install-script URLs to `dev`
    // while leaving `blob/main/...` source-file links on `main`.
    [/https?:\/\/raw\.githubusercontent\.com\/([\w.-]+\/[\w.-]+)\/main\/scripts\/install\.(sh|ps1)\b/gi, "https://raw.githubusercontent.com/$1/dev/scripts/install.$2"],
    [/\bhttps?:\/\/api\.multica\.ai\b/gi, API_ORIGIN],
  ];
}

/**
 * Rewrite every known upstream brand URL in `text` to the configured fork
 * endpoints. Applies to link destinations, code blocks and inline code, plain
 * text, and raw HTML alike.
 */
export function rewriteBrandUrls(text: string): string {
  let out = text;
  for (const [pattern, replacement] of buildRewrites()) {
    out = out.replace(pattern, replacement);
  }
  return out;
}
