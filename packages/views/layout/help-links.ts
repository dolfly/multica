import { useConfigStore } from "@multica/core/config";
import { docsLocalePrefix } from "../common/docs-locale";

// Brand fallback origin: the managed Multica Cloud. `/api/config` omits
// `daemon_app_url` for the managed cloud (and for any self-hosted server that
// has not set MULTICA_APP_URL / FRONTEND_ORIGIN), so these literals are the
// ultimate fallback — mirroring packages/core/workspace/workspace-url.ts.
export const BRAND_APP_ORIGIN = "https://multica.ai";

export interface HelpLinks {
  /** Docs site origin, without a trailing slash (e.g. `https://host/docs`). */
  docsUrl: string;
  changelogUrl: string;
  pricingUrl: string;
  downloadUrl: string;
  termsUrl: string;
  privacyUrl: string;
}

/**
 * Derive the user-visible help links from the deployment's app URL
 * (`daemon_app_url` from `/api/config`), so self-hosted instances link to
 * their own domain. Falls back to the brand origin when no app URL is
 * configured (managed cloud / self-host without MULTICA_APP_URL).
 */
export function resolveHelpLinks(
  daemonAppUrl: string | null | undefined,
): HelpLinks {
  const origin = normalizeAppOrigin(daemonAppUrl) ?? BRAND_APP_ORIGIN;
  return {
    docsUrl: `${origin}/docs`,
    changelogUrl: `${origin}/changelog`,
    pricingUrl: `${origin}/pricing`,
    downloadUrl: `${origin}/download`,
    termsUrl: `${origin}/terms`,
    privacyUrl: `${origin}/privacy`,
  };
}

/**
 * Build a docs URL under the deployment's docs origin, with the UI locale
 * prefix applied (`/zh`, `/zh-Hant`, …; English is prefix-less). `path`
 * starts with `/` (e.g. `/daemon-runtimes`).
 */
export function localizedDocsUrl(
  docsUrl: string,
  language: string | undefined,
  path: string,
): string {
  return `${docsUrl}${docsLocalePrefix(language)}${path}`;
}

/** React hook: help links for the current deployment, from the config store. */
export function useHelpLinks(): HelpLinks {
  const daemonAppUrl = useConfigStore((state) => state.daemonAppUrl);
  return resolveHelpLinks(daemonAppUrl);
}

/**
 * Normalize a possibly-scheme-less app URL into an origin with no path,
 * query, fragment or trailing slash. Returns undefined for empty or
 * non-http(s) input so callers fall back to the brand origin.
 */
function normalizeAppOrigin(
  appUrl: string | null | undefined,
): string | undefined {
  const trimmed = appUrl?.trim();
  if (!trimmed) return undefined;
  try {
    const url = new URL(trimmed);
    if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
    url.pathname = "";
    url.search = "";
    url.hash = "";
    return url.toString().replace(/\/+$/, "");
  } catch {
    // `daemon_app_url` may arrive without a scheme; treat it as a bare host.
    const bare = trimmed.replace(/^.*?:\/\//, "").replace(/[/?#].*$/, "").trim();
    return bare ? `https://${bare}` : undefined;
  }
}
