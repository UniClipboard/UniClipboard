import { setTimeout as delay } from "node:timers/promises";
import { foreground, observer } from "./flows/welcome-memory.mjs";
import { home } from "./flows/home-startup.mjs";

export function detailModal(data) {
  const alerts = data.nodes.filter(node => node.type === "Alert");
  if (alerts.length !== 1) return false;
  const controls = data.nodes.filter(node => node.hittable && node.enabled);
  return foreground({ ...data, nodes: controls.filter(node => node !== alerts[0]) }) &&
    !!find(controls, "detail-back") && !!find(controls, "detail-copy") &&
    controls.some(node => node.label === "Synthetic bench-499");
}

export function iosDriver(target) {
  const drive = observer(target);
  return {
    ios: true,
    snapshot(stage) {
      const data = drive("snapshot", "--observe-only");
      const detail = stage === "detail-499" || stage === "tap-detail-back";
      if (!data || (!foreground(data) && !(detail && detailModal(data)))) return [];
      const nodes = data.nodes.filter(node => node.hittable && node.enabled);
      nodes.visibleText = data.nodes.filter(({ rect }) => rect && rect.width > 0 && rect.height > 0);
      nodes.home = home(data, "D2");
      return nodes;
    },
    press({ rect }) {
      drive("press", String(Math.floor(rect.x+rect.width/2)), String(Math.floor(rect.y+rect.height/2)));
    },
    swipe(up, short) {
      if (short) drive("scroll", "down", "--pixels", "290", "--duration-ms", "700");
      else drive("swipe", "200", up ? "690" : "220", "200", up ? "180" : "720");
    },
    type(value) { drive("type", value); },
    back() { drive("back"); },
  };
}

function find(nodes, key) {
  return nodes.find(node => node.identifier === key || node.label === key);
}

export function settingsRow(nodes, key) {
  const devices = find(nodes, "Devices");
  if (devices) {
    const row = find(nodes, key);
    return row && row.bottom <= devices.top ? row : undefined;
  }
  const row = nodes.find(node => node.identifier === key && node.type === "Button");
  const tab = find(nodes, "main-tab-Devices") ?? find(nodes, "main-tab-expand");
  return row && tab && row.rect.y + row.rect.height <= tab.rect.y ? row : undefined;
}

export function records(nodes) {
  const cards = nodes.filter(node => /^history-(?:card|row)-/.test(node.identifier));
  return (cards.length ? cards : nodes).flatMap(node => {
    const match = cards.length ? node.identifier.match(/^history-(?:card|row)-bench-(\d{3})$/) :
      node.label?.match(/^Synthetic bench-(\d{3})$/);
    return match ? [Number(match[1])] : [];
  });
}

export function androidHome(nodes, dataset) {
  const ids = records(nodes);
  if (!find(nodes, "Search") || !find(nodes, "Settings") || find(nodes, "Back")) return false;
  if (dataset === "D1") return !!find(nodes, "No items") && !ids.length && !find(nodes, "Skip") && !find(nodes, "Next");
  return dataset === "D2" && !find(nodes, "No items") && ids[0] === 499 && ids[1] === 498;
}

export function scrolled(nodes) {
  const ids = records(nodes);
  return ids.length > 0 && ids.every(id => id < 497);
}

export function result(nodes, term, ios) {
  const expected = term === "123" ? 1 : 0;
  const text = nodes.visibleText ?? nodes;
  const input = ios ? find(nodes, "history-search-input")?.value : nodes.find(node => node.input !== undefined)?.input;
  if (input !== term) return false;
  const count = ios ? find(text, "history-search-result-count") : find(nodes, `Results: ${expected}`);
  if (!count || (ios && !new RegExp(`^${expected}\\D`).test(count.label || count.value))) return false;
  const ids = records(nodes);
  return expected ? ids.length === 1 && ids[0] === 123 :
    ids.length === 0 && !!find(text, ios ? `没有“${term}”的结果` : "No items");
}

export function verifySteps(action, steps) {
  const expected = {
    "history-scroll": ["D2", "scroll-away", "D2"],
    "tab-and-detail": Array(3).fill(["D2", "detail-499", "D2", "devices", "settings", "D2"]).flat(),
    "settings-subpages": ["settings", ...["sync", "history", "storage", "network"].flatMap(page =>
      ["open-" + page, "return-" + page]), "D2"],
    "search-typing": [...Array(3).fill(["query-123", "query-998"]).flat(), "D2"],
  }[action];
  if (!expected || JSON.stringify(steps.filter(step => !step.startsWith("tap-"))) !== JSON.stringify(expected)) {
    throw new Error("incomplete interaction");
  }
}

export function interactions(driver, receipt, save) {
  const { ios, snapshot, press, swipe } = driver;
  const until = async (stage, predicate) => {
    receipt.stage = stage;
    save();
    const deadline = performance.now() + 30000;
    do {
      const nodes = snapshot(stage);
      const value = predicate(nodes);
      if (value && performance.now() <= deadline) {
        receipt.steps.push(stage);
        if (!stage.startsWith("tap-")) (receipt.checkpoints ??= []).push({ stage, records: records(nodes) });
        return value;
      }
      await delay(200);
    } while (performance.now() < deadline);
    throw new Error("checkpoint unavailable");
  };
  const tap = async key => {
    press(await until(key.startsWith("Synthetic ") ? "tap-record-499" : `tap-${key}`, nodes => find(nodes, key)));
    await delay(450);
  };
  const root = nodes => find(nodes, ios ? "设置" : "Settings") && !find(nodes, ios ? "settings-back" : "Back");
  const homePage = dataset => until(dataset, nodes => ios ? nodes.home : androidHome(nodes, dataset));
  return {
    ...driver, tap, benchmark: true, settle: delay, home: homePage,
    scrolled: () => until("scroll-away", scrolled),
    detail: () => until("detail-499", nodes => find(nodes, ios ? "detail-back" : "Back") &&
      find(nodes, ios ? "detail-copy" : "Copy") && (nodes.visibleText ?? nodes).some(node =>
        [node.label, node.value].some(text => text?.includes?.("Synthetic bench-499")))),
    devices: () => until("devices", nodes => find(nodes, ios ? "devices-join" : "This device")),
    async settings() {
      await tap(ios ? "main-tab-Preferences" : "Settings");
      await until("settings", nodes => root(nodes) && find(nodes, ios ? "settings-auto-push" : "Sync"));
    },
    async clipboard() {
      if (ios && find(snapshot(), "main-tab-expand")) await tap("main-tab-expand");
      await tap(ios ? "main-tab-Clipboard" : "Clipboard");
      await homePage("D2");
    },
    async query(term) {
      if (ios) await tap("history-search-input");
      driver.type(term);
      await until("query-" + term, nodes => result(nodes, term, ios));
    },
    async subpage(page) {
      const labels = { sync: "Sync", history: "History", storage: "Storage", network: "Advanced network" };
      const markers = { sync: "device-name", history: "history-cleanup", storage: "占用明细", network: "relay-enabled" };
      const key = ios ? page : labels[page];
      const row = nodes => settingsRow(nodes, key);
      for (let count = 0; count < 4 && !row(snapshot()); count++) {
        swipe(true, true);
        await delay(800);
      }
      press(await until("tap-" + key, row));
      await delay(450);
      await until("open-" + page, nodes => ios ? find(nodes.visibleText ?? [], markers[page]) :
        find(nodes, "Back") && find(nodes, key) && !find(nodes, "Clipboard"));
      driver.back();
      await until("return-" + page, nodes => root(nodes) && find(nodes, key));
    },
  };
}
