// Canonical production origin for the docs app. Kept free of `@/` alias
// imports so it can be loaded both at `next build` time (via site.ts) and at
// MDX compile time (via brand-urls.ts, which fumadocs-mdx loads when it
// compiles content into `.source/`).
//
// Self-hosted deployments set DOCS_SITE_ORIGIN (e.g. https://multica.cofire.cn);
// the managed Multica Cloud keeps the brand default below.
const BRAND_SITE_ORIGIN = "https://www.multica.ai";

/**
 * Normalize a user-supplied origin: keep http(s) origins only, drop any
 * path/query/fragment, and trim trailing slashes. Returns null when the value
 * is not a usable absolute http(s) origin.
 */
export function normalizeOrigin(raw: string): string | null {
  try {
    const url = new URL(raw);
    if (url.protocol !== "http:" && url.protocol !== "https:") return null;
    url.pathname = "";
    url.search = "";
    url.hash = "";
    return url.toString().replace(/\/+$/, "");
  } catch {
    return null;
  }
}

/** Resolve the docs site's public origin, falling back to the brand origin. */
export function resolveSiteOrigin(): string {
  const configured = process.env.DOCS_SITE_ORIGIN?.trim();
  if (!configured) return BRAND_SITE_ORIGIN;
  return normalizeOrigin(configured) ?? BRAND_SITE_ORIGIN;
}
