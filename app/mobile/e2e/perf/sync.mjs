import { execFileSync } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { androidFixtureAccess, shell } from "../../../../e2e/mobile/device.mjs";
import { androidDriver, inspect, processList, totalPSS } from "./android.mjs";
import { interactions } from "./interaction.mjs";

const [action, device, name, dir, apk, sha] = process.argv.slice(2);
const driver = androidDriver(device, name);
const { adb, run } = driver;
const pkg = shell.android;
const activity = `${pkg}/app.uniclipboard.engine.HomeActivity`;
const root = `/data/user/0/${pkg}/files/unic-v2`;
const profile = join(dir, "receiver");
const binary = {encoding:null, maxBuffer:128 << 20, stdio:"pipe"};
const map = JSON.parse(readFileSync(join(dir,"derp.json")));
const ports = [map.map_port,map.derp_port].map(port => {
  if (!Number.isInteger(port) || port < 1024 || port > 65535) throw Error("invalid port");
  return `tcp:${port}`;
});

function sample() {
  const batch = commands => run(commands.join(" && echo UNIC_NEXT && ")).split(/\r?\nUNIC_NEXT\r?\n/);
  const identity = ["dumpsys window displays | grep mCurrentFocus=", "ps -A -o PID,NAME"];
  const [focus, list, ticks] = batch([...identity,"getconf CLK_TCK"]);
  const rows = processList(list);
  const stat = "su 0 cat " + rows.map(row => `/proc/${row.pid}/stat`).join(" ");
  const [before, ...parts] = batch([stat,...rows.map(row => `dumpsys meminfo -s ${row.pid}`),stat,...identity]);
  const [after,finalFocus,finalList] = parts.splice(rows.length);
  if (![focus,finalFocus].every(value=>value.includes(activity)) || Number(ticks)!==100 ||
      JSON.stringify(rows)!==JSON.stringify(processList(finalList))) throw Error("invalid package window");
  return rows.map((row,index)=>{
    const [initial,current] = [before,after].map(data=>{
      const line = data.split(/\r?\n/)[index];
      if (!line.startsWith(`${row.pid} (`)) throw Error("wrong process");
      return line.slice(line.lastIndexOf(")")+2).split(" ").map(Number);
    });
    if (initial[19]!==current[19]) throw Error("replaced process");
    return {...row,start:current[19],bytes:totalPSS(parts[index],row)*1024,cpu:(current[11]+current[12])*1e7};
  });
}

if (action==="start") {
  if (inspect(apk).sha256!==sha || run("pm","list","packages",pkg) || !adb("install",apk).includes("Success")) throw Error("install");
  const path = run("pm","path",pkg).replace(/^package:/,"");
  if (!/^\/data\/app\/[~\w=./+-]+\/base.apk$/.test(path) || run("sha256sum",path).split(" ")[0]!==sha) throw Error("wrong APK");
  for (const port of ports) adb("reverse",port,port);
  const access = androidFixtureAccess(device);
  access(["mkdir","-p",root]);
  writeFileSync(join(profile,"d5-map"),map.map_url);
  const input = execFileSync("tar",["-cf","-","-C",profile,"."],{...binary,env:{...process.env,COPYFILE_DISABLE:"1"}});
  access(["tar","-xf","-","-C",root],{input});
  const prefs = `/data/user/0/${pkg}/shared_prefs`;
  access(["mkdir","-p",prefs]);
  access(["dd",`of=${prefs}/home-layout.xml`],{input:'<map><boolean name="guide-complete" value="true" /></map>'});
  if (!run("am","start","-W","-n",activity).includes("Status: ok")) throw Error("start");
  const proof = {steps:[]};
  await interactions(driver, proof, () => {}).home("D1");
  console.log(proof.checkpoints[0].stage);
} else if (action==="sample") {
  console.log(JSON.stringify(sample()));
} else if (action==="stop") {
  run("am","force-stop",pkg);
  const access = androidFixtureAccess(device);
  const paths = ["unic.db","history"];
  if (access(["find",root,"-name","unic.db-wal"]).trim()) paths.push("unic.db-wal");
  const input = access(["tar","-cf","-","-C",root,...paths],binary);
  execFileSync("tar",["-xf","-","-C",profile],{...binary,input});
  for (const port of ports) adb("reverse","--remove",port);
  if (!adb("uninstall",pkg).includes("Success")) throw Error("uninstall");
} else throw Error("action");
