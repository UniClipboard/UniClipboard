import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import ts from "typescript";

// Check component ownership as well as the resolved native states in the shell flow.
// An instantaneous demo save may finish between two accessibility snapshots.
export function evaluateSettingsInteractions(expoRoot, law) {
  const violations = [];
  for (const file of law.developer_pages) {
    const path = resolve(expoRoot, file);
    if (file.endsWith(".swift")) {
      const swift = readFileSync(path, "utf8");
      const policy = swift.match(/struct TransportPolicySection: View \{[\s\S]*?\n\}/)?.[0] ?? "";
      const monitor = swift.match(/struct SmoothnessSection: View \{[\s\S]*?\n\}/)?.[0] ?? "";
      if (!policy.includes("developer-transport-enabled") || !policy.includes("state.editSettings") ||
          policy.includes("smoothnessMonitor") || policy.includes(".disabled(") ||
          !monitor.includes("smoothnessMonitor.snapshotJSON()") || !monitor.includes("developer-smoothness-refresh")) {
        violations.push({ruleId: "SPEC-MOB-SETTINGS-LOCAL-UPDATE", location: file,
          message: "Keep transport writes local and independent of the frame monitor"});
      }
      continue;
    }
    const source = ts.createSourceFile(path, readFileSync(path, "utf8"), ts.ScriptTarget.Latest, true);
    let hasPolicy = false;
    let hasMonitor = false;
    let hasSwitch = false;
    function report(node, message) {
      const line = source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1;
      violations.push({ ruleId: "SPEC-MOB-SETTINGS-LOCAL-UPDATE", location: `${file}:${line}`, message });
    }

    function visit(node, owner) {
      if (ts.isFunctionLike(node)) {
        const scope = {};
        ts.forEachChild(node, (child) => visit(child, scope));
        if (scope.policy && scope.page) {
          report(scope.policy, "Keep the transport subscription outside the form and smoothness monitor owner.");
        }
        return;
      }
      if (owner && ts.isCallExpression(node)) {
        const fn = node.expression;
        if (ts.isIdentifier(fn) && fn.text === "useTransportPolicy") {
          owner.policy = node;
          hasPolicy = true;
        }
        if (ts.isPropertyAccessExpression(fn) && fn.name.text === "getSmoothnessSnapshot") owner.page = true;
      }
      if (owner && (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node))) {
        if (node.tagName.getText(source) === "IosSheetForm") owner.page = true;
        const attrs = node.attributes.properties.filter(ts.isJsxAttribute);
        const id = attrs.find((a) => a.name.getText(source) === "testID")?.initializer;
        if (id && ts.isStringLiteral(id)) {
          if (id.text.startsWith("developer-smoothness-")) {
            owner.page = true;
            hasMonitor = true;
          }
          if (id.text.startsWith("developer-transport-")) {
            if (id.text === "developer-transport-enabled") hasSwitch = true;
            const disabled = attrs.find((a) => a.name.getText(source) === "disabled");
            if (disabled && /\bsaving\b/.test(disabled.getText(source))) {
              report(disabled, `${id.text} must not dim during a shared policy save.`);
            }
          }
        }
      }
      ts.forEachChild(node, (child) => visit(child, owner));
    }
    visit(source);
    if (!hasPolicy || !hasMonitor || !hasSwitch) {
      report(source, "Missing policy subscription, transport switch or smoothness monitor. Check gate coverage.");
    }
  }
  return violations;
}
