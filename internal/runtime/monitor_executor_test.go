package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMonitorShowsStartedProgramAndPinnedScript(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, programRun := driverProject(t, "pass", 10000)
	cfg := e.Config.Configuration.Executors["test:step/driver"]
	program := filepath.Base(cfg.Executable)
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Root, "runner.sh"), []byte("exec \"$@\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Args = append([]string{"runner.sh", cfg.Executable}, cfg.Args...)
	cfg.Executable = shell
	cfg.Files["runner.sh"] = "runner.sh"
	e.Config.Configuration.Executors["test:step/driver"] = cfg
	scriptRun := driverStart(t, e)
	for _, row := range []struct{ id, kind, name string }{{programRun, "program", program}, {scriptRun, "script", "runner.sh"}} {
		if err := e.Drive(ctx, row.id); err != nil {
			t.Fatal(err)
		}
		view, err := e.MonitorView(ctx, row.id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Run.Status != "completed" || len(view.Run.Attempts) == 0 || view.Run.Executors != nil {
			t.Fatalf("expected completed Run with projected executor names only, got %s", view.Run.Status)
		}
		for id, a := range view.Run.Attempts {
			got := view.ProgramExecutors[id]
			if a.Started == nil || got.Kind != row.kind || got.Name != row.name {
				t.Fatalf("observed start %v, executor %+v", a.Started, got)
			}
		}
	}
}
