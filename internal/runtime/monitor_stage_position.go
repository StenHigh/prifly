package runtime

import (
	"slices"

	"github.com/stenhigh/prifly/internal/local"
)

// MonitorStagePosition uses stage names from one recorded Run snapshot.
type MonitorStagePosition struct {
	Kind   string   `json:"kind"`
	Stages []string `json:"stages"`
}

func monitorStagePosition(r Run, board *MonitorBoard) *MonitorStagePosition {
	single := func(kind, stage string) *MonitorStagePosition {
		if stage == "" {
			return nil
		}
		return &MonitorStagePosition{kind, []string{stage}}
	}
	stageOf := func(activation, attempt string) string {
		if a := r.Attempts[attempt]; a != nil {
			activation = a.ActivationID
		}
		if a := r.Activations[activation]; a != nil {
			return a.StageID
		}
		return ""
	}
	if d := r.PendingDecision; d != nil {
		if d.OwnerTarget != nil {
			return single("question", stageOf(d.OwnerTarget.ActivationID, ""))
		}
		return single("question", stageOf("", d.AttemptID))
	}
	if finish := runFinish(r); finish != nil {
		return single("finished", finish.StageID)
	}
	if r.terminal() || r.Status == "uncertain" {
		if f := runFailure(r); f != nil {
			for i := len(r.Diagnostics) - 1; i >= 0; i-- {
				d := r.Diagnostics[i]
				if d.ID == f.DiagnosticID {
					if stage := stageOf(d.ActivationID, d.AttemptID); stage != "" {
						return single("stopped", stage)
					}
					break
				}
			}
		}
		return nil
	}
	if board == nil {
		board = monitorBoard(r, local.MonitorRead{})
	}
	// Prefer admitted attempts to ready stages, and leaf stages to their open containers.
	best := 0
	var names []string
	for _, s := range board.Stages {
		if s.StageID == "" {
			continue
		}
		rank := 2
		switch {
		case len(s.Attempts) > 0:
			rank = 3
		case s.Kind == "parallel" || s.Kind == "call" || s.Kind == "repeat":
			rank = 1
		}
		if rank < best {
			continue
		}
		if rank > best {
			best, names = rank, nil
		}
		names = append(names, s.StageID)
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	return &MonitorStagePosition{"current", slices.Compact(names)}
}
