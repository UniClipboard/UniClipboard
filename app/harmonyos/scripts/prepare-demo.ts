// Materialize a separate application. No native library, OS grants or production profile.
import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { listDemoSceneDefinitions } from "../../expo/src/engine/demoScenes";
import { DEMO_NEARBY_LABEL, DEMO_NEARBY_PEERS, demoNearbyDevice } from "../../expo/src/engine/demoNearby";
import { resolveDemoSeedForScene } from "../../expo/src/engine/demoSeed";

const root = resolve(import.meta.dir, "..");
const out = join(root, "build", "demo");
const main = "entry/src/main";
const ets = main + "/ets";
function copy(src: string, target = src) {
  cpSync(join(root, src), join(out, target), { recursive: true });
}
function write(path: string, value: unknown) {
  writeFileSync(join(out, path), JSON.stringify(value));
}
function read(path: string) {
  return JSON.parse(readFileSync(join(root, path), "utf8"));
}
rmSync(out, { recursive: true, force: true });
mkdirSync(join(out, ets), { recursive: true });
for (const path of ["AppScope", "hvigor", "hvigorfile.ts", "build-profile.json5", "oh-package.json5",
  "entry/hvigorfile.ts", main + "/resources", ets + "/pages"]) copy(path);
for (const name of ["Engine", "Cards", "Nearby", "Components", "Preferences", "Devices", "HistoryDock", "QuickActions", "WordPicker", "HistorySearch", "RecordContent", "RecordView"]) copy(ets + "/" + name + ".ets");
copy("demo/Provider.ets", ets + "/Provider.ets");
copy("demo/EntryAbility.ets", ets + "/entryability/EntryAbility.ets");
copy("demo/Scenes.ets", ets + "/pages/Scenes.ets");

const app = read("AppScope/app.json5");
app.app.bundleName = "app.uniclipboard.harmony.demo.dev";
write("AppScope/app.json5", app);
write("AppScope/resources/base/element/string.json", { string: [{ name: "app_name", value: "Unic Demo" }] });
const config = read(main + "/module.json5");
delete config.module.requestPermissions;
config.module.abilities[0].skills = config.module.abilities[0].skills.filter(
  (skill: { actions: string[] }) => skill.actions.includes("action.system.home"));
write(main + "/module.json5", config);
write(main + "/resources/base/profile/main_pages.json", { src: ["pages/Scenes", "pages/Index"] });
const profile = read("entry/build-profile.json5");
delete profile.buildOption.externalNativeOptions;
write("entry/build-profile.json5", profile);
write("entry/oh-package.json5", { name: "entry", version: "1.0.0", dependencies: {} });

// HarmonyOS first ships with Engine. Its only initial flow is onboarding.
const scenes = listDemoSceneDefinitions().filter(({ seed }) =>
  seed.stage === "main" || seed.stage === "onboarding");
const ids = new Set<string>();
mkdirSync(join(out, main, "resources/rawfile"), { recursive: true });
for (const { id } of scenes) {
  if (!/^[a-z0-9-]+$/.test(id) || ids.has(id)) throw Error("Invalid or duplicate scene id");
  ids.add(id);
  const seed = resolveDemoSeedForScene(id);
  if (!seed) throw Error("Missing scene " + id);
  const nearby = {
    label: DEMO_NEARBY_LABEL,
    peers: id === "devices-empty" ? [] : DEMO_NEARBY_PEERS.map(({ label, handle }) => ({
      label, handle, device: demoNearbyDevice(handle, handle, ""),
    })),
  };
  write(main + "/resources/rawfile/" + id + ".json", { ...seed, nearby });
}
const catalog = scenes.map(({id, description, category}) => ({id, description, category}));
write(main + "/resources/rawfile/catalog.json", catalog);
console.log("Prepared", ids.size, "Expo scenes");
