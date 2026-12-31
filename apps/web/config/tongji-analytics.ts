type RuntimeEnv = Record<string, string | undefined>;

// Tongji (self-hosted analytics) is configured by two values: the script
// source and the site id it reports to. The site id is a UUID; anything
// else is rejected rather than interpolated into the script tag.
const WEBSITE_ID_PATTERN = /^[a-zA-Z0-9-]{8,64}$/;

export interface TongjiConfig {
  /** Absolute http(s) URL of the analytics script, e.g. `https://tongji.cofire.cn/script.js`. */
  scriptSrc: string;
  /** The `data-website-id` value the script reports under. */
  websiteId: string;
}

/**
 * Resolve the Tongji analytics config from the runtime env.
 *
 * Opt-in: returns undefined unless both `TONGJI_SCRIPT_SRC` and
 * `TONGJI_WEBSITE_ID` are set and valid, so local dev and self-hosted
 * images without it load no analytics script. Read by the Next.js server at
 * runtime (not a NEXT_PUBLIC_* build-time var), so operators can toggle it
 * without a rebuild.
 */
export function resolveTongjiConfig(env: RuntimeEnv): TongjiConfig | undefined {
  const scriptSrc = env.TONGJI_SCRIPT_SRC?.trim();
  const websiteId = env.TONGJI_WEBSITE_ID?.trim();
  if (!scriptSrc || !websiteId) return undefined;

  try {
    const url = new URL(scriptSrc);
    if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
  } catch {
    return undefined;
  }

  if (!WEBSITE_ID_PATTERN.test(websiteId)) return undefined;
  return { scriptSrc, websiteId };
}
