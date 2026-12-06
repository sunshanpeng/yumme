#!/usr/bin/env bash
# 前端设计系统控件与导航防裁切静态门禁：
# 禁止在 web/src/components/ui/ 外残留裸原生表单控件（<select>/<textarea>/<details>/原生复选框或未隐藏文件输入），
# 并禁止导航样式通过 overflow-x-auto + 隐藏滚动条造成静默裁切。
set -euo pipefail

node -e '
const fs = require("node:fs");
const path = require("node:path");

const root = path.resolve("web/src");
const uiDir = path.join(root, "components", "ui") + path.sep;
const genDir = path.join(root, "gen") + path.sep;
const failures = [];

function walk(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walk(full);
      continue;
    }
    if (!/\.(tsx?|css)$/.test(entry.name)) continue;
    if (full.startsWith(genDir) || /\.test\.tsx?$/.test(entry.name)) continue;
    inspectFile(full);
  }
}

function lineNumberAt(content, index) {
  return content.slice(0, index).split("\n").length;
}

function rel(file) {
  return path.relative(process.cwd(), file);
}

function inspectFile(file) {
  const content = fs.readFileSync(file, "utf8");
  if (file.endsWith(".css")) {
    const hiddenScroll = /(?:scrollbar-width\s*:\s*none|::-webkit-scrollbar)/g;
    for (const match of content.matchAll(hiddenScroll)) {
      failures.push(`${rel(file)}:${lineNumberAt(content, match.index)}: 禁止隐藏滚动条（易造成窄屏静默裁切）`);
    }
    for (const navClass of [".segmented-nav", ".context-nav", ".tabs-nav"]) {
      const ruleRe = new RegExp(`\\${navClass}\\b[^}]*\\}`, "g");
      for (const match of content.matchAll(ruleRe)) {
        if (match[0].includes("overflow-x-auto")) {
          failures.push(`${rel(file)}:${lineNumberAt(content, match.index)}: ${navClass} 禁止使用 overflow-x-auto，请使用自动换行布局`);
        }
      }
    }
    return;
  }

  if (file.startsWith(uiDir)) return;

  const rawTagRe = /<(select|textarea|details|summary)(?=[\s>/])/g;
  for (const match of content.matchAll(rawTagRe)) {
    failures.push(`${rel(file)}:${lineNumberAt(content, match.index)}: 禁止在 components/ui 外直接使用原生 <${match[1]}>，请使用设计系统组件`);
  }

  const rawTypeRe = /\btype\s*=\s*(?:"(checkbox|radio)"|\x27(checkbox|radio)\x27)/g;
  for (const match of content.matchAll(rawTypeRe)) {
    const kind = match[1] || match[2];
    failures.push(`${rel(file)}:${lineNumberAt(content, match.index)}: 禁止在 components/ui 外直接使用原生 type="${kind}"`);
  }

  const fileInputMarkerRe = /<input\b/g;
  for (const match of content.matchAll(fileInputMarkerRe)) {
    const start = match.index;
    let i = start + 6;
    let depth = 0;
    let quote = "";
    while (i < content.length) {
      const ch = content[i];
      if (quote) {
        if (ch === "\\" ) {
          i += 2;
          continue;
        }
        if (ch === quote) quote = "";
      } else if (ch === "\"" || ch === "\x27" || ch === "`") {
        quote = ch;
      } else if (ch === "{") {
        depth++;
      } else if (ch === "}" && depth > 0) {
        depth--;
      } else if (ch === ">" && depth === 0) {
        break;
      }
      i++;
    }
    const tag = content.slice(start, i + 1);
    if (/\btype\s*=\s*(?:"file"|\x27file\x27)/.test(tag) && !/\b(?:hidden|sr-only)\b/.test(tag)) {
      failures.push(`${rel(file)}:${lineNumberAt(content, start)}: 原生 file 输入必须使用 hidden/sr-only 并绑定自定义触发器`);
    }
  }
}

walk(root);
if (failures.length) {
  console.error("前端控件与导航规范检查失败：\n" + failures.map((item) => "  - " + item).join("\n"));
  process.exit(1);
}
'
