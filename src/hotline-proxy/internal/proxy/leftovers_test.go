package proxy_test

import (
	"bytes"
	"context"
	"runtime/pprof"
	"slices"
	"strings"
)

// Scenarios run side by side in one process, so a check for goroutines left
// running after a scenario cannot look at every goroutine in the process:
// it would see the other scenarios' goroutines too. Instead each scenario
// runs under its own pprof label (a name tag Go keeps on a goroutine), and a
// goroutine started by a labelled goroutine gets the same label. The check
// then looks only at goroutines with the scenario's label.
//
// A goroutine the Go runtime starts on its own, such as the one that runs a
// time.AfterFunc callback, carries no label, so the check cannot see it.

// scenarioLabel is the pprof label that names the scenario a goroutine
// belongs to.
const scenarioLabel = "hotline-scenario"

// underScenario labels the calling goroutine, and every goroutine it starts
// from now on, as part of scenario id. It returns ctx with the label.
func underScenario(ctx context.Context, id string) context.Context {
	ctx = pprof.WithLabels(ctx, pprof.Labels(scenarioLabel, id))
	pprof.SetGoroutineLabels(ctx)
	return ctx
}

// leftovers are the stacks of the goroutines of scenario id still running,
// other than the caller and those whose stack holds any of ignore. The
// goroutine profile groups goroutines with the same stack and labels, so
// each stack stands for one or more goroutines.
func leftovers(id string, ignore ...string) []string {
	var profile bytes.Buffer
	// Written to a buffer, so it cannot fail.
	_ = pprof.Lookup("goroutine").WriteTo(&profile, 1)
	label := `"` + scenarioLabel + `":"` + id + `"`
	var found []string
	for _, stack := range strings.Split(profile.String(), "\n\n") {
		switch {
		case !strings.Contains(stack, label):
		case strings.Contains(stack, "runtime/pprof.writeGoroutine"):
			// The caller, writing this profile.
		case slices.ContainsFunc(ignore, func(part string) bool { return strings.Contains(stack, part) }):
		default:
			found = append(found, stack)
		}
	}
	return found
}
