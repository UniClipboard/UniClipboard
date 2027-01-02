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
import assert from "node:assert/strict";
const page = {
  appBundleId: "app.uniclipboard.UniClipboard.dev",
  observation: {mode:"observe-only", activationPerformed:false, appState:"runningForeground"},
  nodes: [{label:"欢迎使用 Unic"}, ...["setup-start-clean","onboarding-next"].map(identifier=>({identifier,hittable:true,enabled:true}))]
};
assert.equal(welcome(page),true);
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
