// @vitest-environment node
import { describe, expect, it } from "vitest";
import {
  customRuntimeDocsHref,
  daemonRuntimesDocsHref,
} from "./runtime-docs";

const DOCS_URL = "https://multica.cofire.cn/docs";

describe("runtime docs links", () => {
  it.each([
    ["en", "https://multica.cofire.cn/docs/daemon-runtimes"],
    ["zh-Hans", "https://multica.cofire.cn/docs/zh/daemon-runtimes"],
    ["zh-Hant", "https://multica.cofire.cn/docs/zh-Hant/daemon-runtimes"],
    ["ja", "https://multica.cofire.cn/docs/ja/daemon-runtimes"],
    ["ko", "https://multica.cofire.cn/docs/ko/daemon-runtimes"],
    ["fr", "https://multica.cofire.cn/docs/fr/daemon-runtimes"],
  ])("localizes the daemon guide for %s", (language, expected) => {
    expect(daemonRuntimesDocsHref(DOCS_URL, language)).toBe(expected);
  });

  it("adds the localized custom runtime section", () => {
    expect(customRuntimeDocsHref(DOCS_URL, "zh-Hans")).toBe(
      `https://multica.cofire.cn/docs/zh/daemon-runtimes#${encodeURIComponent("自定义运行时配置")}`,
    );
    expect(customRuntimeDocsHref(DOCS_URL, "zh-Hant")).toBe(
      `https://multica.cofire.cn/docs/zh-Hant/daemon-runtimes#${encodeURIComponent("自定義執行時配置")}`,
    );
    expect(customRuntimeDocsHref(DOCS_URL, "fr")).toBe(
      `https://multica.cofire.cn/docs/fr/daemon-runtimes#${encodeURIComponent("profils-de-runtime-personnalisés")}`,
    );
  });
});
