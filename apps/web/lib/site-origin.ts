// Canonical marketing origin for the web app, used anywhere we emit an
// absolute URL for search engines or crawlers (metadataBase, sitemap,
// robots.txt, structured data, llms.txt). Self-hosted deployments set
// NEXT_PUBLIC_SITE_URL to their own origin (e.g. https://multica.cofire.cn);
// the managed Multica Cloud keeps the brand default below.
const BRAND_SITE_ORIGIN = "https://www.multica.ai";

/**
 * Resolve the site's public origin. Prefers `NEXT_PUBLIC_SITE_URL` when it
 * is a valid http(s) origin (path/query/fragment dropped, trailing slashes
 * trimmed), falling back to the brand origin otherwise.
 */
export function resolveSiteOrigin(): string {
  const configured = process.env.NEXT_PUBLIC_SITE_URL?.trim();
  if (!configured) return BRAND_SITE_ORIGIN;
  try {
    const url = new URL(configured);
    if (url.protocol !== "http:" && url.protocol !== "https:") {
      return BRAND_SITE_ORIGIN;
    }
    url.pathname = "";
    url.search = "";
    url.hash = "";
    return url.toString().replace(/\/+$/, "");
  } catch {
    return BRAND_SITE_ORIGIN;
  }
}
