// Run: bun web/src/md.test.mjs — the smallest check that fails if the markdown
// renderer regresses on the shapes the model actually emits.
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import MD from "./md.jsx";

const sample = `Here's the order that unblocks the most, with why.

**1. Fix the ICP triggers** (5 min, I can do it now)
Everything downstream fails without this.

---

- bullet one
- bullet two

\`\`\`
industries: B2B SaaS
\`\`\`

1. numbered
2. second`;

const html = renderToStaticMarkup(React.createElement(MD, { text: sample }));
const checks = {
  strong: html.includes("<strong>1. Fix the ICP triggers</strong>"),
  noLiteralAsterisks: !html.includes("**"),
  hr: html.includes("<hr/>"),
  bullets: (html.match(/<ul><li>/g) || []).length === 1,
  numbered: (html.match(/<ol><li>/g) || []).length === 1,
  fencedCode: html.includes("<pre><code>industries: B2B SaaS</code></pre>")
};
const failed = Object.entries(checks).filter(([, ok]) => !ok).map(([k]) => k);
if (failed.length) {
  console.error("FAILED:", failed.join(", "), "\n\n" + html);
  process.exit(1);
}
console.log("ok:", Object.keys(checks).join(", "));
