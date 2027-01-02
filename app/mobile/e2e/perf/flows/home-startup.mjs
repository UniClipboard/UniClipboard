import { pathToFileURL } from "node:url";
import { setTimeout as delay } from "node:timers/promises";
import { iosTestContainer, shell } from "../../../../../e2e/mobile/device.mjs";
import verifyWelcome, { foreground, observer } from "./welcome-memory.mjs";

export const title = "iOS completed setup checkpoint";
export const only = "ios";

async function setup(tap, shot, visible) {
  await shot("welcome");
  await tap("onboarding-next");
  await shot("sync");
  await tap("onboarding-next");
  await visible("onboarding-skip");
  await shot("system");
  await tap("onboarding-start-config");
  await visible("onboarding-pair-later");
  await shot("config");
  await tap("onboarding-pair-later");
  await shot("caps");
  await tap("onboarding-caps-done");
  await shot("ready");
  await tap("onboarding-finish");
  await shot("consent");
  await tap("onboarding-telemetry-decline");
}

export default async function completeSetup(ctx, tap = key => ctx.id(key).tap(), shot = async () => {}) {
  await verifyWelcome(ctx);
  const visible = key => ctx.expect(ctx.id(key)).toBeVisible({ timeout: 30000 });
  await setup(tap, shot, visible);
  await visible("home-add-menu");
}

function control(data, key) {
  return data.nodes.find(node => node.identifier === key && node.hittable && node.enabled);
}

export function home(data, dataset) {
  if (!data || !foreground(data) || !control(data, "home-add-menu") ||
      data.nodes.some(node => /^(onboarding-|setup-|home-add-action-)/.test(node.identifier))) return false;
  const cards = data.nodes.filter(node => /^history-(card|row)-/.test(node.identifier) && node.hittable);
  const empty = data.nodes.some(node => node.label === "空空如也");
  if (dataset === "D1") return empty && !cards.length;
  return dataset === "D2" && !empty && [499, 498, 497].every((index, position) =>
    cards[position]?.identifier === `history-card-bench-${index}`);
}

export async function background(drive, target, pause = delay) {
  drive("home");
  await pause(1000);
  for (let attempt = 0; attempt < 10; attempt++) {
    const app = drive("appstate");
    if (app.source !== "runner" || app.appBundleId !== shell.ios || app.device_udid !== target) {
      throw new Error("unverified app state");
    }
    if (["runningBackground", "runningBackgroundSuspended"].includes(app.state)) {
      return { state: app.state, observations: attempt + 1 };
    }
    if (app.state !== "runningForeground") throw new Error("lost process");
    await pause(200);
  }
  throw new Error("still foreground");
}

async function execute(action, target, dataset) {
  if (action === "seed" || action === "verify") {
    const { history } = await import("../../fixtures/perf/history.mjs");
    return history(iosTestContainer(target), dataset, action === "seed");
  }
  const drive = observer(target);
  const snapshot = () => drive("snapshot", "--observe-only");
  const until = async predicate => {
    const deadline = performance.now() + 15000;
    do {
      const data = snapshot();
      if (data && foreground(data) && predicate(data)) return data;
      await delay(100);
    } while (performance.now() < deadline);
    throw new Error("checkpoint unavailable");
  };
  const visible = key => until(data => control(data, key));
  const press = node => {
    const { x, y, width, height } = node.rect;
    drive("press", String(Math.floor(x + width / 2)), String(Math.floor(y + height / 2)));
  };
  const menu = "home-add-menu";
  const opened = data => ["camera", "file", "clipboard"].every(key => control(data, "home-add-action-" + key));
  switch (action) {
    case "setup":
      await setup(async key => press(control(await visible(key), key)), () => delay(650), visible);
      await until(data => home(data, "D1"));
      break;
    case "visible":
      await until(data => home(data, dataset));
      break;
    case "open":
      press(control(await until(data => home(data, dataset)), menu));
      await until(opened);
      break;
    case "restore":
      press(control(await until(opened), menu));
      await until(data => home(data, dataset));
      break;
    case "background":
      return background(drive, target);
    default:
      throw new Error("unknown checkpoint");
  }
  return { action, verified: true };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    console.log(JSON.stringify(await execute(...process.argv.slice(2))));
  } catch {
    process.exitCode = 1;
  }
}
