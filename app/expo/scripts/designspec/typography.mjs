import { readFileSync } from "node:fs";
import { resolve } from "node:path";

export function evaluateIosTypographyLaws(root, law) {
  const violations = [];
  for (const file of law.scoped_files) {
    const source = readFileSync(resolve(root, file), "utf8");
    const report = (rule, match, message) => violations.push({
      ruleId: "SPEC-MOB-IOS-" + rule,
      location: file + ":" + source.slice(0, match.index).split("\n").length,
      message,
    });
    for (const match of source.matchAll(/\.font\(\.system\(\s*size:\s*([\d.]+)/g)) {
      const size = Number(match[1]);
      if (size < law.min_font_size_pt) report("FONT-MIN", match, "Font below Caption 2");
      if (law.require_integer_pt && !Number.isInteger(size)) report("FONT-INTEGER", match, "Fractional font size");
      if (!law.allowed_sizes_pt.includes(size)) report("FONT-SCALE", match, "Unsupported size " + size);
    }
    const close = [...source.matchAll(/Glyph\("x",[^)]*\)\s*\.frame\(width:\s*(\d+),\s*height:\s*(\d+)\)/g)];
    if (!close.length || close.length !== [...source.matchAll(/Glyph\("x",/g)].length) {
      report("HIT-TARGET", {index: 0}, "Close controls must declare their hit area");
    }
    for (const match of close) {
      if (Math.min(+match[1], +match[2]) < law.min_close_button_hit_pt) {
        report("HIT-TARGET", match, "Close button below minimum hit area");
      }
    }
  }
  return violations;
}
