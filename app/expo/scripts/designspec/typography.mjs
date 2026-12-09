import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import ts from "typescript";

const CLOSE_BUTTON_STYLE_NAMES = new Set(["closeBtn", "circleButton"]);

function getPropertyName(nameNode) {
  if (ts.isIdentifier(nameNode) || ts.isStringLiteral(nameNode)) {
    return nameNode.text;
  }
  return null;
}

function getNumericLiteral(expr) {
  if (ts.isNumericLiteral(expr)) {
    return Number(expr.text);
  }
  if (
    ts.isPrefixUnaryExpression(expr) &&
    expr.operator === ts.SyntaxKind.MinusToken &&
    ts.isNumericLiteral(expr.operand)
  ) {
    return -Number(expr.operand.text);
  }
  return null;
}

function lineNumberOf(sourceFile, node) {
  return sourceFile.getLineAndCharacterOfPosition(node.getStart(sourceFile)).line + 1;
}

/**
 * Evaluates Apple HIG typography & close-button hit-target laws over scoped iOS TSX files.
 */
export function evaluateIosTypographyLaws(expoRoot, law) {
  const violations = [];
  const allowedSet = new Set(law.allowed_sizes_pt);

  for (const relPath of law.scoped_files) {
    const absPath = resolve(expoRoot, relPath);
    const content = readFileSync(absPath, "utf8");
    const sourceFile = ts.createSourceFile(absPath, content, ts.ScriptTarget.Latest, true);

    const checkObjectProps = (objNode, styleName) => {
      let widthVal = null;
      let heightVal = null;
      let widthLine = null;
      let heightLine = null;

      for (const prop of objNode.properties) {
        if (!ts.isPropertyAssignment(prop)) continue;
        const propName = getPropertyName(prop.name);
        if (!propName) continue;

        if (propName === "fontSize") {
          const size = getNumericLiteral(prop.initializer);
          if (size === null) continue;
          const line = lineNumberOf(sourceFile, prop);
          const ctx = styleName ? `${relPath}:${line} (${styleName})` : `${relPath}:${line}`;

          if (size < law.min_font_size_pt) {
            violations.push({
              ruleId: "SPEC-MOB-IOS-FONT-MIN",
              location: ctx,
              message: `fontSize ${size}pt is below Apple HIG minimum ${law.min_font_size_pt}pt (Caption 2)`,
            });
          }
          if (law.require_integer_pt && !Number.isInteger(size)) {
            violations.push({
              ruleId: "SPEC-MOB-IOS-FONT-INTEGER",
              location: ctx,
              message: `fontSize ${size}pt uses a non-HIG fractional point size`,
            });
          }
          if (!allowedSet.has(size)) {
            violations.push({
              ruleId: "SPEC-MOB-IOS-FONT-SCALE",
              location: ctx,
              message: `fontSize ${size}pt is outside Apple HIG Dynamic Type scale [${law.allowed_sizes_pt.join(", ")}]`,
            });
          }
        }

        if (propName === "width") {
          widthVal = getNumericLiteral(prop.initializer);
          widthLine = lineNumberOf(sourceFile, prop);
        }
        if (propName === "height") {
          heightVal = getNumericLiteral(prop.initializer);
          heightLine = lineNumberOf(sourceFile, prop);
        }
      }

      if (styleName && CLOSE_BUTTON_STYLE_NAMES.has(styleName)) {
        if (widthVal !== null && widthVal < law.min_close_button_hit_pt) {
          violations.push({
            ruleId: "SPEC-MOB-IOS-HIT-TARGET",
            location: `${relPath}:${widthLine} (${styleName})`,
            message: `${styleName}.width ${widthVal}pt is below Apple HIG ${law.min_close_button_hit_pt}pt tap target`,
          });
        }
        if (heightVal !== null && heightVal < law.min_close_button_hit_pt) {
          violations.push({
            ruleId: "SPEC-MOB-IOS-HIT-TARGET",
            location: `${relPath}:${heightLine} (${styleName})`,
            message: `${styleName}.height ${heightVal}pt is below Apple HIG ${law.min_close_button_hit_pt}pt tap target`,
          });
        }
      }
    };

    const visit = (node) => {
      // Match StyleSheet.create({ styleName: { ... } })
      if (
        ts.isCallExpression(node) &&
        ts.isPropertyAccessExpression(node.expression) &&
        node.expression.expression.getText(sourceFile) === "StyleSheet" &&
        node.expression.name.text === "create" &&
        node.arguments[0] &&
        ts.isObjectLiteralExpression(node.arguments[0])
      ) {
        for (const prop of node.arguments[0].properties) {
          if (ts.isPropertyAssignment(prop) && ts.isObjectLiteralExpression(prop.initializer)) {
            checkObjectProps(prop.initializer, getPropertyName(prop.name));
          }
        }
        return;
      }

      // Match inline style objects containing fontSize
      if (ts.isObjectLiteralExpression(node)) {
        const hasFontSize = node.properties.some(
          (p) => ts.isPropertyAssignment(p) && getPropertyName(p.name) === "fontSize",
        );
        if (hasFontSize) {
          checkObjectProps(node, null);
        }
      }

      ts.forEachChild(node, visit);
    };

    visit(sourceFile);
  }

  return violations;
}
