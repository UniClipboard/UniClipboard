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

function evaluateAndroidSheetFile(expoRoot, law) {
  const violations = [];
  const relPath = law.android_sheet_file;
  const absPath = resolve(expoRoot, relPath);
  if (!existsSync(absPath)) {
    violations.push({
      ruleId: "SPEC-MOB-SHEET-KEYBOARD-LISTENER",
      location: relPath,
      message: `Android bottom sheet file not found: ${relPath}`,
    });
    return violations;
  }

  const content = readFileSync(absPath, "utf8");
  const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);

  let hasShowListener = false;
  let hasHideListener = false;
  let hasFullscreenTopOrHeight = false;
  let hasStatusBarTopInset = false;
  let hasKeyboardPaddingBottom = false;

  const keyboardDerivedVars = new Set();
  const isKeyboardText = (text) => {
    if (/keyboard/i.test(text)) return true;
    for (const v of keyboardDerivedVars) {
      if (new RegExp(`\\b${v}\\b`).test(text)) return true;
    }
    return false;
  };
  const isKeyboardExpr = (expr) => isKeyboardText(expr.getText(sourceFile));

  // Collect local variables derived from keyboard state (e.g. `const expanded = fullScreen || keyboardOpen`).
  const collectDerived = (node) => {
    if (
      ts.isVariableDeclaration(node) &&
      ts.isIdentifier(node.name) &&
      node.initializer &&
      isKeyboardText(node.initializer.getText(sourceFile))
    ) {
      keyboardDerivedVars.add(node.name.text);
    }
    ts.forEachChild(node, collectDerived);
  };
  collectDerived(sourceFile);

  const visit = (node) => {
    // 1. Check Keyboard.addListener('keyboardDidShow'|'keyboardWillShow' / Hide)
    if (
      ts.isCallExpression(node) &&
      ts.isPropertyAccessExpression(node.expression) &&
      node.expression.expression.getText(sourceFile) === "Keyboard" &&
      node.expression.name.text === "addListener" &&
      node.arguments[0] &&
      ts.isStringLiteral(node.arguments[0])
    ) {
      const ev = node.arguments[0].text;
      if (ev === "keyboardDidShow" || ev === "keyboardWillShow") {
        hasShowListener = true;
      }
      if (ev === "keyboardDidHide" || ev === "keyboardWillHide") {
        hasHideListener = true;
      }
    }

    // 2. Check style object properties for full-screen expansion & keyboard bottom inset
    if (ts.isPropertyAssignment(node)) {
      const propName = getPropertyName(node.name);
      const initText = node.initializer.getText(sourceFile);

      if (propName === "top") {
        // e.g. top: keyboardOpen ? 0 : undefined, or top: 0 inside a keyboard-gated style object
        if (initText === "0" || (isKeyboardExpr(node.initializer) && /\b0\b/.test(initText))) {
          hasFullscreenTopOrHeight = true;
        }
      }
      if (propName === "height" || propName === "minHeight") {
        if (isKeyboardExpr(node.initializer) && /windowHeight|100%/.test(initText)) {
          hasFullscreenTopOrHeight = true;
        }
      }
      if (propName === "paddingTop" && /insets\.top/.test(initText)) {
        hasStatusBarTopInset = true;
      }
      if (propName === "paddingBottom" && isKeyboardExpr(node.initializer)) {
        hasKeyboardPaddingBottom = true;
      }
    }

    ts.forEachChild(node, visit);
  };

  visit(sourceFile);

  if (!hasShowListener || !hasHideListener) {
    violations.push({
      ruleId: "SPEC-MOB-SHEET-KEYBOARD-LISTENER",
      location: relPath,
      message:
        "AppBottomSheet.android.tsx must subscribe to Keyboard.addListener for both show (keyboardDidShow/keyboardWillShow) and hide (keyboardDidHide/keyboardWillHide) events",
    });
  }

  if (law.require_fullscreen_on_keyboard) {
    if (!hasFullscreenTopOrHeight || !hasStatusBarTopInset) {
      violations.push({
        ruleId: "SPEC-MOB-SHEET-KEYBOARD-FULLSCREEN",
        location: relPath,
        message:
          "AppBottomSheet.android.tsx must expand to full screen (top: 0 or full windowHeight with insets.top clearance) while the soft keyboard is visible so inputs are never occluded",
      });
    }
    if (!hasKeyboardPaddingBottom) {
      violations.push({
        ruleId: "SPEC-MOB-SHEET-KEYBOARD-INSET",
        location: relPath,
        message:
          "AppBottomSheet.android.tsx must apply keyboard-aware paddingBottom while the soft keyboard is visible so focused inputs and actions stay above the keyboard",
      });
    }
  }

  return violations;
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
        if (getJsxTagName(openTag.tagName) === "AppBottomSheet") {
          checked = true;
          let hasFullScreenTrue = false;
          for (const attr of openTag.attributes.properties) {
            if (!ts.isJsxAttribute(attr)) continue;
            if (attr.name.getText(sourceFile) !== "fullScreen") continue;
            if (!attr.initializer) {
              hasFullScreenTrue = true;
            } else if (
              ts.isJsxExpression(attr.initializer) &&
              attr.initializer.expression &&
              attr.initializer.expression.kind === ts.SyntaxKind.TrueKeyword
            ) {
              hasFullScreenTrue = true;
            }
          }
          if (!hasFullScreenTrue) {
            const line = lineNumberOf(sourceFile, openTag);
            violations.push({
              ruleId: "SPEC-MOB-SHEET-PRIMARY-INPUT-FULLSCREEN",
              location: `${relPath}:${line}`,
              message:
                "Primary input sheet must set fullScreen on <AppBottomSheet> so it opens full-screen with zero half-sheet-to-fullscreen layout jump when the keyboard appears",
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
        message: `Expected <AppBottomSheet fullScreen> in primary input sheet ${relPath}`,
      });
    }
  }
  return violations;
}

/**
 * Evaluates bottom-sheet keyboard full-screen expansion laws across Android & iOS.
 */
export function evaluateSheetKeyboardLaws(expoRoot, law) {
  return [
    ...evaluateAndroidSheetFile(expoRoot, law),
    ...evaluateIosInputSheetDetents(expoRoot, law),
    ...evaluatePrimaryInputSheets(expoRoot, law),
  ];
}
