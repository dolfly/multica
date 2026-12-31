import Script from "next/script";
import { resolveTongjiConfig } from "@/config/tongji-analytics";

/**
 * Tongji self-hosted analytics. Rendered by the root layout only when both
 * TONGJI_SCRIPT_SRC and TONGJI_WEBSITE_ID are set (config/tongji-analytics.ts);
 * otherwise omitted entirely. The `<script defer>` shape matches the provider's
 * install snippet so the page load is never blocked.
 */
export function TongjiAnalytics() {
  const config = resolveTongjiConfig(process.env);
  if (!config) return null;

  return (
    <Script
      defer
      strategy="afterInteractive"
      src={config.scriptSrc}
      data-website-id={config.websiteId}
    />
  );
}
