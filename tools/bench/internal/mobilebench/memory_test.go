package mobilebench

import (
	"os/exec"
	"testing"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

func TestWelcomeWindow(t *testing.T) {
	initial := sampler.ProcessSample{PID: 7, StartTicks: 8}
	var points []point
	for index, second := range offsets {
		elapsed := time.Duration(second) * time.Second
		points = append(points, point{second, elapsed, elapsed + time.Millisecond, 7, 8, []uint64{3, 1, 2, 9}[index] << 20, []uint64{6, 5, 4, 8}[index] << 20})
	}
	result, err := metrics(initial, points)
	if err != nil || len(result) != 4 {
		t.Fatalf("invalid metrics %v %v", result, err)
	}
	for index, value := range []float64{2, 9, 5, 8} {
		if result[index].Value != value || result[index].Unit != "MiB" {
			t.Fatal(result)
		}
	}
	if _, err = metrics(initial, points[:3]); err == nil {
		t.Fatal("accepted missing late observation")
	}
	for _, change := range []func(*point){
		func(item *point) { item.PID++ },
		func(item *point) { item.Start++ },
		func(item *point) { item.Footprint = 0 },
		func(item *point) { item.RSS = 0 },
		func(item *point) { item.Target++ },
		func(item *point) { item.Begin-- },
		func(item *point) { item.End += time.Second },
	} {
		bad := append([]point(nil), points...)
		change(&bad[1])
		if _, err = metrics(initial, bad); err == nil {
			t.Fatal("invalid point accepted")
		}
	}
}

func TestWelcomePage(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	cmd := exec.Command("node", "--input-type=module", "-e", `
import { welcome } from "./app/mobile/e2e/perf/flows/welcome-memory.mjs";
import { home, background } from "./app/mobile/e2e/perf/flows/home-startup.mjs";
import assert from "node:assert/strict";
const page = {
  appBundleId: "app.uniclipboard.UniClipboard.dev",
  observation: {mode:"observe-only", activationPerformed:false, appState:"runningForeground"},
  nodes: [{label:"欢迎使用 Unic"}, ...["setup-start-clean","onboarding-next"].map(identifier=>({identifier,hittable:true,enabled:true}))]
};
assert.equal(welcome(page),true);
const menu = {identifier:"home-add-menu",hittable:true,enabled:true};
const cards = [499,498,497].map(index => ({identifier:"history-card-bench-"+index,hittable:true}));
const empty = {label:"空空如也"};
const history = {...page,nodes:[menu,...cards]};
assert.equal(home(history,"D2"),true);
assert.equal(home({...page,nodes:[menu,empty]},"D1"),true);
assert.equal(home(page,"D1"),false);
assert.equal(home(history,"D1"),false);
for (const nodes of [[menu], [menu,empty], [menu,...[...cards].reverse()], [menu,...cards,empty],
  [menu,...cards,...page.nodes], [menu,...cards,{identifier:"home-add-action-file"}]]) {
  assert.equal(home({...page,nodes},"D2"),false);
}
assert.equal(home({...history, observation:{...page.observation,activationPerformed:true}},"D2"),false);
const app = {appBundleId:page.appBundleId,source:"runner",device_udid:"test",state:"runningBackground"};
const states = [{...app,state:"runningForeground"},app];
const pause = async () => {};
assert.deepEqual(await background(action => action === "home" ? null : states.shift(), "test", pause),
  {state:"runningBackground", observations:2});
for (const invalid of [{source:"session"},{device_udid:"other"},{appBundleId:"other"},
  {state:"runningForeground"},{state:"notRunning"},{state:"unknown"}]) {
  await assert.rejects(background(() => ({...app,...invalid}), "test", pause));
}
for (const override of [
  {nodes:[]}, {nodes:page.nodes.slice(1)}, {appBundleId:"other"}, {nodes:[...page.nodes,{type:"Alert"}]},
  {observation:{...page.observation,activationPerformed:true}}, {observation:{...page.observation,appState:"background"}}
]) assert.equal(welcome({...page,...override}),false);
`)
	cmd.Dir = "../../../.."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, output)
	}
}

func TestHomeRound(t *testing.T) {
	initial := sampler.ProcessSample{PID: 7, StartTicks: 8}
	var points []point
	for index, second := range steady {
		elapsed := time.Duration(second) * time.Second
		points = append(points, point{second, elapsed, elapsed, 7, 8, uint64(index+1) << 20, uint64(10-index) << 20})
	}
	times := milestones{time.Second, 2 * time.Second, 3 * time.Second}
	proof := homeProof{Restart: times, Resume: times, Verified: true, Background: true}
	result, err := homeMetrics(initial, points, &proof)
	if err != nil || len(result) != 6 || result[0].Value != 1000 || result[3].Value != 2000 ||
		result[4].Value != 3.5 || result[5].Value != 7.5 {
		t.Fatalf("%v %v", result, err)
	}
	for _, change := range []func(*homeProof){
		func(proof *homeProof) { proof.Restart.Interactive = 0 },
		func(proof *homeProof) { proof.Resume.Visible = proof.Resume.Interactive },
		func(proof *homeProof) { proof.Resume.Restored = 26 * time.Second },
		func(proof *homeProof) { proof.Background = false },
		func(proof *homeProof) { proof.Verified = false },
	} {
		bad := proof
		change(&bad)
		if _, err := homeMetrics(initial, points, &bad); err == nil {
			t.Fatal("accepted incomplete interaction")
		}
	}
	if _, err := homeMetrics(initial, points[:5], &proof); err == nil {
		t.Fatal("accepted missing sample")
	}
	for _, change := range []func(*point){
		func(item *point) { item.PID++ },
		func(item *point) { item.Start++ },
		func(item *point) { item.Footprint = 0 },
		func(item *point) { item.End += time.Second },
	} {
		bad := append([]point(nil), points...)
		change(&bad[3])
		if _, err := homeMetrics(initial, bad, &proof); err == nil {
			t.Fatal("accepted invalid steady sample")
		}
	}
}
