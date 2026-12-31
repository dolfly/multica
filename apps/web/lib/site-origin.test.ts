// @vitest-environment node
import { afterEach, describe, expect, it } from "vitest";
import { resolveSiteOrigin } from "./site-origin";

const ORIGINAL = process.env.NEXT_PUBLIC_SITE_URL;

afterEach(() => {
  if (ORIGINAL === undefined) delete process.env.NEXT_PUBLIC_SITE_URL;
  else process.env.NEXT_PUBLIC_SITE_URL = ORIGINAL;
});

describe("resolveSiteOrigin", () => {
  it("falls back to the brand origin when unset", () => {
    delete process.env.NEXT_PUBLIC_SITE_URL;
    expect(resolveSiteOrigin()).toBe("https://www.multica.ai");
  });

  it("honours NEXT_PUBLIC_SITE_URL", () => {
    process.env.NEXT_PUBLIC_SITE_URL = "https://multica.cofire.cn";
    expect(resolveSiteOrigin()).toBe("https://multica.cofire.cn");
  });

  it("strips path, query, fragment and trailing slashes", () => {
    process.env.NEXT_PUBLIC_SITE_URL = "https://multica.cofire.cn/console/?x=1#y";
    expect(resolveSiteOrigin()).toBe("https://multica.cofire.cn");
  });

  it("rejects non-http(s) or unparseable values", () => {
    process.env.NEXT_PUBLIC_SITE_URL = "ftp://multica.cofire.cn";
    expect(resolveSiteOrigin()).toBe("https://www.multica.ai");

    process.env.NEXT_PUBLIC_SITE_URL = "not a url";
    expect(resolveSiteOrigin()).toBe("https://www.multica.ai");
  });
});
