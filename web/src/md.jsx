// Minimal markdown for assistant replies: headings, lists, rules, code fences
// and inline bold/code. Rendered as React nodes, never innerHTML, so model text
// cannot inject markup.
const INLINE = /(\*\*[^*]+\*\*|`[^`]+`)/g;

function inline(text, key) {
  return text.split(INLINE).filter(Boolean).map((part, i) => {
    if (part.startsWith("**") && part.endsWith("**")) {
      return <strong key={`${key}-${i}`}>{part.slice(2, -2)}</strong>;
    }
    if (part.startsWith("`") && part.endsWith("`")) {
      return <code key={`${key}-${i}`}>{part.slice(1, -1)}</code>;
    }
    return part;
  });
}

function blocks(text) {
  const out = [];
  const lines = String(text ?? "").split("\n");
  let para = [];
  let list = null; // {ordered, items}

  const flushPara = () => {
    if (para.length) {
      out.push({ type: "p", text: para.join("\n") });
      para = [];
    }
  };
  const flushList = () => {
    if (list) {
      out.push(list);
      list = null;
    }
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].replace(/\s+$/, "");
    const trimmed = line.trim();

    // Fenced code: consume until the closing fence.
    if (trimmed.startsWith("```")) {
      flushPara();
      flushList();
      const code = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) {
        code.push(lines[i]);
        i++;
      }
      out.push({ type: "code", lines: code });
      continue;
    }
    if (/^(---|\*\*\*|___)$/.test(trimmed)) {
      flushPara();
      flushList();
      out.push({ type: "hr" });
      continue;
    }
    const heading = line.match(/^(#{1,6})\s+(.*)$/);
    if (heading) {
      flushPara();
      flushList();
      out.push({ type: "h", level: heading[1].length, text: heading[2] });
      continue;
    }
    const bullet = line.match(/^\s*[-*+]\s+(.*)$/);
    const numbered = line.match(/^\s*\d+[.)]\s+(.*)$/);
    if (bullet || numbered) {
      flushPara();
      const ordered = Boolean(numbered);
      if (!list || list.ordered !== ordered) {
        flushList();
        list = { type: "list", ordered, items: [] };
      }
      list.items.push((bullet || numbered)[1]);
      continue;
    }
    if (trimmed === "") {
      flushPara();
      flushList();
      continue;
    }
    flushList();
    // A line that is entirely bold opens its own block: model replies use that
    // shape for item headings, and merging it with the body reads as one wall.
    if (/^\*\*[^*]+\*\*\s*$/.test(line.trim()) && para.length) {
      flushPara();
    }
    if (/^\*\*[^*]+\*\*\s*$/.test(line.trim())) {
      out.push({ type: "h", level: 4, text: line.trim().slice(2, -2) });
      continue;
    }
    para.push(line);
  }
  flushPara();
  flushList();
  return out;
}

export default function MD({ text }) {
  const nodes = blocks(text);
  return nodes.map((node, i) => {
    switch (node.type) {
      case "hr": return <hr key={i} />;
      case "h": {
        const Tag = node.level <= 2 ? "h3" : "h4";
        return <Tag key={i}>{inline(node.text, i)}</Tag>;
      }
      case "code":
        return <pre key={i}><code>{node.lines.join("\n")}</code></pre>;
      case "list": {
        const Tag = node.ordered ? "ol" : "ul";
        return <Tag key={i}>{node.items.map((item, j) => <li key={j}>{inline(item, `${i}-${j}`)}</li>)}</Tag>;
      }
      default:
        return <p key={i}>{inline(node.text, i)}</p>;
    }
  });
}
