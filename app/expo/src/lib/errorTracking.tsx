import React from "react";
import { Pressable, StyleSheet, Text, View } from "react-native";
import { unicEngineNative } from "../engine/nativeModule";

interface JSExceptionFrame {
  function: string;
  filename?: string;
  lineno?: number;
  colno?: number;
  in_app?: boolean;
  platform: "javascript";
  lang: "javascript";
}

const MAX_FRAMES = 32;
const SAFE_TYPE_RE = /^[A-Za-z0-9._:-]{1,48}$/;

let globalInstalled = false;

function sanitizeType(err: unknown): string {
  if (err && typeof err === "object" && "name" in err && typeof err.name === "string") {
    const name = err.name.trim();
    if (SAFE_TYPE_RE.test(name)) {
      return `js.${name}`;
    }
  }
  return "js.Error";
}

function sanitizeFilename(raw: string): string {
  const cleaned = raw.split(/[?#]/)[0].replace(/\\/g, "/").trim();
  if (!cleaned) {
    return "";
  }
  const srcIdx = cleaned.indexOf("/src/");
  if (srcIdx >= 0) {
    return cleaned.slice(srcIdx + 1).slice(-160);
  }
  const lastSlash = cleaned.lastIndexOf("/");
  const base = lastSlash >= 0 ? cleaned.slice(lastSlash + 1) : cleaned;
  return base.slice(-160);
}

/**
 * Parses a React Native / Hermes / JSC stack string into canonical bottom-up
 * frames (oldest caller first, crash site last).
 */
export function parseJSStack(stack: string | undefined): JSExceptionFrame[] {
  if (!stack) {
    return [];
  }
  const topDown: JSExceptionFrame[] = [];
  const lines = stack.split("\n");
  for (const rawLine of lines) {
    if (topDown.length >= MAX_FRAMES) {
      break;
    }
    const line = rawLine.trim();
    if (!line) {
      continue;
    }
    // V8 / Hermes format: "at funcName (file:line:col)" or "at file:line:col"
    let match = /^at\s+(?:(.+?)\s+\()?(.+?):(\d+):(\d+)\)?$/.exec(line);
    if (!match) {
      // JSC / Hermes compact format: "funcName@file:line:col"
      match = /^(.+?)@(.+?):(\d+):(\d+)$/.exec(line);
    }
    if (!match) {
      continue;
    }
    const fn = (match[1] || "<anonymous>").trim().slice(0, 160);
    const filename = sanitizeFilename(match[2] || "");
    const lineno = Number.parseInt(match[3], 10) || 0;
    const colno = Number.parseInt(match[4], 10) || 0;
    const inApp = filename.startsWith("src/") || (!filename.includes("node_modules") && filename !== "");
    topDown.push({
      function: fn,
      filename: filename || undefined,
      lineno: lineno > 0 ? lineno : undefined,
      colno: colno > 0 ? colno : undefined,
      in_app: inApp,
      platform: "javascript",
      lang: "javascript",
    });
  }
  return topDown.reverse();
}

export function reportJSException(error: unknown, handled: boolean): void {
  const stack =
    error && typeof error === "object" && "stack" in error && typeof error.stack === "string"
      ? error.stack
      : undefined;
  void unicEngineNative.recordException({
    process_role: "mobile_js",
    type: sanitizeType(error),
    handled,
    frames: parseJSStack(stack),
  });
}

interface GlobalErrorUtils {
  getGlobalHandler?: () => ((error: unknown, isFatal?: boolean) => void) | undefined;
  setGlobalHandler?: (handler: (error: unknown, isFatal?: boolean) => void) => void;
}

export function installGlobalErrorTracking(): void {
  if (globalInstalled) {
    return;
  }
  globalInstalled = true;
  const errorUtils = (globalThis as { ErrorUtils?: GlobalErrorUtils }).ErrorUtils;
  if (!errorUtils?.setGlobalHandler) {
    return;
  }
  const previous = errorUtils.getGlobalHandler?.();
  errorUtils.setGlobalHandler((error: unknown, isFatal?: boolean) => {
    reportJSException(error, !isFatal);
    previous?.(error, isFatal);
  });
}

interface BoundaryProps {
  children: React.ReactNode;
}

interface BoundaryState {
  hasError: boolean;
}

export class AppErrorBoundary extends React.Component<BoundaryProps, BoundaryState> {
  state: BoundaryState = { hasError: false };

  static getDerivedStateFromError(): BoundaryState {
    return { hasError: true };
  }

  componentDidCatch(error: Error): void {
    reportJSException(error, true);
  }

  private handleReset = () => {
    this.setState({ hasError: false });
  };

  render() {
    if (this.state.hasError) {
      return (
        <View style={styles.container}>
          <Text style={styles.title}>Something went wrong</Text>
          <Pressable onPress={this.handleReset} style={styles.button}>
            <Text style={styles.buttonText}>Reload</Text>
          </Pressable>
        </View>
      );
    }
    return this.props.children;
  }
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    alignItems: "center",
    justifyContent: "center",
    padding: 24,
  },
  title: {
    fontSize: 17,
    fontWeight: "600",
    marginBottom: 16,
  },
  button: {
    paddingHorizontal: 20,
    paddingVertical: 10,
    borderRadius: 8,
    backgroundColor: "#2563EB",
  },
  buttonText: {
    color: "#FFFFFF",
    fontSize: 15,
    fontWeight: "600",
  },
});
