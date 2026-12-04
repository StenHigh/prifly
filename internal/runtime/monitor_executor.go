package runtime

import (
	"path/filepath"
	"strings"
)

// MonitorProgramExecutor exposes display names from a pinned binding. Arguments,
// environment values and local absolute paths stay out of the monitor.
type MonitorProgramExecutor struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func monitorProgramExecutors(r Run) map[string]MonitorProgramExecutor {
	names := make(map[string]MonitorProgramExecutor)
	for id, attempt := range r.Attempts {
		if attempt.Session != nil {
			continue
		}
		step := r.Steps[attempt.StepID]
		if step == nil {
			continue
		}
		executor, ok := r.Executors[executorKey(r, step.Ref, step.Ref.ID)]
		if !ok || executor.Config.Executable == "" {
			continue
		}
		cfg := executor.Config
		program := filepath.Base(cfg.Executable)
		name := MonitorProgramExecutor{Kind: "program", Name: program}
		// Only a script actually passed as the entry point counts. A second
		// argument could be an input file. Inline commands can contain secrets.
		if len(cfg.Args) > 0 {
			arg := strings.TrimPrefix(cfg.Args[0], "./")
			_, pinned := executor.Files[arg]
			if pinned && !strings.HasPrefix(arg, "-") && interpreterScript(program, filepath.Ext(arg)) {
				name = MonitorProgramExecutor{Kind: "script", Name: filepath.Base(arg)}
			}
		}
		names[id] = name
	}
	return names
}

func interpreterScript(program, ext string) bool {
	switch program {
	case "python", "python3":
		return ext == ".py"
	case "node", "nodejs":
		return ext == ".js" || ext == ".mjs" || ext == ".cjs"
	case "bash", "sh", "dash", "zsh":
		return ext == ".sh" || ext == ".bash"
	case "ruby":
		return ext == ".rb"
	case "perl":
		return ext == ".pl"
	}
	return false
}
