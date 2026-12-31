// @vitest-environment node
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import remarkStringify from "remark-stringify";
import { unified } from "unified";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { remarkRewriteBrandUrls } from "./remark-rewrite-brand-urls";

const ENV_KEYS = ["DOCS_SITE_ORIGIN", "DOCS_GITHUB_REPO", "DOCS_API_ORIGIN"] as const;

beforeEach(() => {
  vi.resetModules();
  for (const key of ENV_KEYS) delete process.env[key];
});

afterEach(() => {
  for (const key of ENV_KEYS) delete process.env[key];
});

async function rewrite(markdown: string): Promise<string> {
  const result = await unified()
    .use(remarkParse)
    .use(remarkGfm)
    .use(remarkRewriteBrandUrls)
    .use(remarkStringify)
    .process(markdown);
  return String(result);
}

describe("remarkRewriteBrandUrls", () => {
  it("rewrites markdown link destinations", async () => {
    const out = await rewrite("[download](https://multica.ai/download)");
    expect(out).toContain("https://www.multica.ai/download");
    expect(out).not.toContain("https://multica.ai/download");
  });

  it("rewrites the main repo link and leaves sibling repos", async () => {
    const out = await rewrite(
      "[issues](https://github.com/multica-ai/multica/issues) [themes](https://github.com/multica-ai/multica-themes)",
    );
    expect(out).toContain("https://github.com/dolfly/multica/issues");
    expect(out).toContain("https://github.com/multica-ai/multica-themes");
  });

  it("rewrites URLs inside fenced code blocks", async () => {
    const out = await rewrite(
      "```bash\ncurl -fsSL https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.sh | bash\n```",
    );
    expect(out).toContain("https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.sh");
    expect(out).not.toContain("multica-ai/multica/main/scripts/install.sh");
    expect(out).not.toContain("/multica/main/scripts/install.sh");
  });

  it("rewrites URLs inside inline code", async () => {
    const out = await rewrite("run `curl https://multica.ai/install` now");
    expect(out).toContain("https://www.multica.ai/install");
  });

  it("rewrites URLs inside plain text", async () => {
    const out = await rewrite("See https://multica.ai for details.");
    expect(out).toContain("https://www.multica.ai");
  });
});
