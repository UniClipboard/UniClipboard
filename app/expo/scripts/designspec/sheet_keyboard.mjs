import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import ts from "typescript";

function collectTsxFiles(dir) {
  if (!existsSync(dir)) return [];
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...collectTsxFiles(full));
    } else if (entry.name.endsWith(".tsx")) {
      out.push(full);
    }
  }
  return out;
}

function lineNumberOf(sourceFile, node) {
  return sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile)).line + 1;
}

function getPropertyName(nameNode) {
  if (ts.isIdentifier(nameNode) || ts.isStringLiteral(nameNode)) {
    return nameNode.text;
  }
  return null;
}

function getJsxTagName(tagName) {
  if (ts.isIdentifier(tagName)) return tagName.text;
  if (ts.isPropertyAccessExpression(tagName)) return tagName.name.text;
  return null;
}

function subtreeHasTextInput(node) {
  let found = false;
  const walk = (n) => {
    if (found) return;
    if (ts.isJsxOpeningElement(n) || ts.isJsxSelfClosingElement(n)) {
      const name = getJsxTagName(n.tagName);
      if (name === "TextInput" || name === "TextField" || name === "AppTextField") {
        found = true;
        return;
      }
    }
    ts.forEachChild(n, walk);
  };
  walk(node);
  return found;
}

function extractDetentStrings(expr, constArrays) {
  if (ts.isArrayLiteralExpression(expr)) {
    return expr.elements
      .filter((el) => ts.isStringLiteral(el))
      .map((el) => el.text);
  }
  if (ts.isIdentifier(expr) && constArrays.has(expr.text)) {
    return constArrays.get(expr.text);
  }
  return null;
}

function evaluateIosInputSheetDetents(expoRoot, law) {
  if (!law.ios_require_large_detent) return [];
  const violations = [];
  const srcRoot = resolve(expoRoot, "src");
  const files = collectTsxFiles(srcRoot);

  for (const absPath of files) {
    const content = readFileSync(absPath, "utf8");
    if (!content.includes("IosBottomSheet")) continue;

    const relPath = relative(expoRoot, absPath).replace(/\\/g, "/");
    const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);
    const constArrays = new Map();

    // Collect top-level const detent arrays (e.g. const DETENTS = ['medium', 'large'])
    const collectConsts = (node) => {
      if (
        ts.isVariableDeclaration(node) &&
        ts.isIdentifier(node.name) &&
        node.initializer &&
        ts.isArrayLiteralExpression(node.initializer)
      ) {
        const strs = node.initializer.elements
          .filter((el) => ts.isStringLiteral(el))
          .map((el) => el.text);
        if (strs.length > 0) constArrays.set(node.name.text, strs);
      }
      ts.forEachChild(node, collectConsts);
    };
    collectConsts(sourceFile);

    const checkSheetElement = (node) => {
      if (ts.isJsxElement(node)) {
        const openTag = node.openingElement;
        if (getJsxTagName(openTag.tagName) === "IosBottomSheet") {
          const isBridgeSheet = relPath === "src/components/ui/AppBottomSheet.ios.tsx";
          const hasInput = isBridgeSheet || subtreeHasTextInput(node);
          if (hasInput) {
            let detentsAttr = null;
            let fitToContentsTrue = false;

            for (const attr of openTag.attributes.properties) {
              if (!ts.isJsxAttribute(attr)) continue;
              const attrName = attr.name.getText(sourceFile);
              if (attrName === "detents" && attr.initializer && ts.isJsxExpression(attr.initializer) && attr.initializer.expression) {
                detentsAttr = attr.initializer.expression;
              }
              if (attrName === "fitToContents") {
                if (!attr.initializer) {
                  fitToContentsTrue = true;
                } else if (
                  ts.isJsxExpression(attr.initializer) &&
                  attr.initializer.expression &&
                  attr.initializer.expression.kind === ts.SyntaxKind.TrueKeyword
                ) {
                  fitToContentsTrue = true;
                }
              }
            }

            const line = lineNumberOf(sourceFile, openTag);
            if (fitToContentsTrue) {
              violations.push({
                ruleId: "SPEC-MOB-IOS-SHEET-KEYBOARD-DETENT",
                location: `${relPath}:${line}`,
                message:
                  "IosBottomSheet hosting text input must not use fitToContents (must allow 'large' detent so keyboard never occludes input)",
              });
            }
            if (detentsAttr) {
              const detents = extractDetentStrings(detentsAttr, constArrays);
              if (detents && !detents.includes("large")) {
                violations.push({
                  ruleId: "SPEC-MOB-IOS-SHEET-KEYBOARD-DETENT",
                  location: `${relPath}:${line}`,
                  message: `IosBottomSheet hosting text input specifies detents=[${detents.join(", ")}] without 'large'; sheet cannot expand to full screen when keyboard opens`,
                });
              }
            }
          }
        }
      }
      ts.forEachChild(node, checkSheetElement);
    };

    checkSheetElement(sourceFile);
  }

  return violations;
}

function evaluatePrimaryInputSheets(expoRoot, law) {
  if (!law.require_primary_input_fullscreen) return [];
  const violations = [];
  for (const relPath of law.primary_input_sheet_files ?? []) {
    const absPath = resolve(expoRoot, relPath);
    if (!existsSync(absPath)) {
      violations.push({
        ruleId: "SPEC-MOB-SHEET-PRIMARY-INPUT-FULLSCREEN",
        location: relPath,
        message: `Primary input sheet file not found: ${relPath}`,
      });
      continue;
    }
    const content = readFileSync(absPath, "utf8");
    const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);
    let checked = false;

    const visit = (node) => {
      if (ts.isJsxElement(node)) {
        const openTag = node.openingElement;
        if (getJsxTagName(openTag.tagName) === "IosBottomSheet" && subtreeHasTextInput(node)) {
          checked = true;
          const attr = openTag.attributes.properties.find(
            (item) => ts.isJsxAttribute(item) && item.name.getText(sourceFile) === "detents",
          );
          const init = attr?.initializer;
          const value = init && ts.isJsxExpression(init) && init.expression;
          const first = value && ts.isArrayLiteralExpression(value) && value.elements[0];
          if (!first || !ts.isStringLiteral(first) || first.text !== "large") {
            const line = lineNumberOf(sourceFile, openTag);
            violations.push({
              ruleId: "SPEC-MOB-SHEET-PRIMARY-INPUT-FULLSCREEN",
              location: `${relPath}:${line}`,
              message:
                "The pairing sheet must start at the large detent before the keyboard appears",
            });
          }
        }
      }
      ts.forEachChild(node, visit);
    };

    visit(sourceFile);
    if (!checked) {
      violations.push({
        ruleId: "SPEC-MOB-SHEET-PRIMARY-INPUT-FULLSCREEN",
        location: relPath,
        message: `Expected <IosBottomSheet> with a text input in primary input sheet ${relPath}`,
      });
    }
  }
  return violations;
}

/**
 * Evaluates bottom-sheet keyboard full-screen expansion laws on iOS.
 */
export function evaluateSheetKeyboardLaws(expoRoot, law) {
  return [
    ...evaluateIosInputSheetDetents(expoRoot, law),
    ...evaluatePrimaryInputSheets(expoRoot, law),
  ];
}
