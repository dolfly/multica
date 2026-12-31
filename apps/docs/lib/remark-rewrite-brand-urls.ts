import type { Root } from "mdast";
import { rewriteBrandUrls } from "./brand-urls";

type MdxNode = {
  type?: string;
  url?: unknown;
  value?: unknown;
  attributes?: Array<{ type?: string; value?: unknown }>;
  children?: MdxNode[];
};

function rewriteText(value: unknown): unknown {
  return typeof value === "string" ? rewriteBrandUrls(value) : value;
}

function walk(node: MdxNode): void {
  if (!node || typeof node !== "object") return;

  if (typeof node.url === "string") node.url = rewriteBrandUrls(node.url);
  if (typeof node.value === "string") node.value = rewriteBrandUrls(node.value);
  if (Array.isArray(node.attributes)) {
    for (const attribute of node.attributes) {
      if (attribute && typeof attribute.value === "string") {
        attribute.value = rewriteBrandUrls(attribute.value);
      }
    }
  }
  if (Array.isArray(node.children)) {
    for (const child of node.children) walk(child);
  }
}

/**
 * Remark plugin: rewrite upstream brand URLs (`multica.ai`,
 * `github.com/multica-ai/multica`, `api.multica.ai`, …) to the fork's
 * configured endpoints while fumadocs-mdx compiles the docs content. Operates
 * on the Markdown AST, so link destinations (`link.url`), code blocks and
 * inline code (`code.value` / `inlineCode.value`), plain text (`text.value`)
 * and raw HTML (`html.value`) are all covered; `<include>`d files surface as
 * nested `root` nodes and are walked the same way.
 */
export function remarkRewriteBrandUrls() {
  return (tree: Root) => {
    walk(tree as unknown as MdxNode);
  };
}
