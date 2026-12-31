// @vitest-environment node
import { describe, expect, it } from "vitest";
import { resolveTongjiConfig } from "./tongji-analytics";

describe("resolveTongjiConfig", () => {
  it("returns undefined when either value is missing", () => {
    expect(resolveTongjiConfig({})).toBeUndefined();
    expect(
      resolveTongjiConfig({ TONGJI_SCRIPT_SRC: "https://tongji.cofire.cn/script.js" }),
    ).toBeUndefined();
    expect(
      resolveTongjiConfig({ TONGJI_WEBSITE_ID: "fdea9c74-ba21-4df3-b727-465603806881" }),
    ).toBeUndefined();
  });

  it("resolves a valid config and trims surrounding whitespace", () => {
    expect(
      resolveTongjiConfig({
        TONGJI_SCRIPT_SRC: " https://tongji.cofire.cn/script.js ",
        TONGJI_WEBSITE_ID: " fdea9c74-ba21-4df3-b727-465603806881 ",
      }),
    ).toEqual({
      scriptSrc: "https://tongji.cofire.cn/script.js",
      websiteId: "fdea9c74-ba21-4df3-b727-465603806881",
    });
  });

  it("rejects non-http(s) script sources", () => {
    expect(
      resolveTongjiConfig({
        TONGJI_SCRIPT_SRC: "javascript:alert(1)",
        TONGJI_WEBSITE_ID: "fdea9c74-ba21-4df3-b727-465603806881",
      }),
    ).toBeUndefined();
    expect(
      resolveTongjiConfig({
        TONGJI_SCRIPT_SRC: "//tongji.cofire.cn/script.js",
        TONGJI_WEBSITE_ID: "fdea9c74-ba21-4df3-b727-465603806881",
      }),
    ).toBeUndefined();
  });

  it("rejects malformed website ids", () => {
    expect(
      resolveTongjiConfig({
        TONGJI_SCRIPT_SRC: "https://tongji.cofire.cn/script.js",
        TONGJI_WEBSITE_ID: "fdea9c74'; alert(1); //",
      }),
    ).toBeUndefined();
  });
});
