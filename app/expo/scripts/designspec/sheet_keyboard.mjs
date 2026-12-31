import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import ts from "typescript";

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

function evaluateIosInputSheetDetents(expoRoot, law) {
  if (!law.ios_require_large_detent) return [];
  const folder = resolve(expoRoot, "../ios/Unic");
  const violations = [];
  // SwiftUI sheets default to large. Check all overrides, including nested forms.
  for (const file of readdirSync(folder).filter(name => name.endsWith(".swift"))) {
    const source = readFileSync(join(folder, file), "utf8");
    for (const match of source.matchAll(/\.presentationDetents\(([^)]*)\)/g)) {
      if (!match[1].includes(".large") || (file === "Devices.swift" && match[1].includes(".medium"))) {
        violations.push({ruleId: "SPEC-MOB-SHEET-IOS-LARGE", location: file,
          message: "Allow large sheets and open pairing at full height"});
      }
    }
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
