package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/stenhigh/prifly/internal/local"
)

var (
	monitorCodexID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	monitorMRSHA   = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	monitorMRRepo  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(?:/[a-zA-Z0-9_][a-zA-Z0-9_.-]*){2,}$`)
	monitorMRRef   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]{0,254}$`)
)

// ValidCodexChatID accepts only an exact session ID, because Codex also
// accepts session names which are not stable and can select another chat.
func ValidCodexChatID(id string) bool { return monitorCodexID.MatchString(id) }

// MonitorMRApproval names the exact handoff displayed in the local monitor.
// Chat and Version are included in the approval digest checked at submission.
type MonitorMRApproval struct {
	URL             string `json:"url"`
	IID             int64  `json:"iid"`
	SourceBranch    string `json:"source_branch"`
	TargetBranch    string `json:"target_branch"`
	Head            string `json:"head"`
	Status          string `json:"status"`
	Review          string `json:"review"`
	Chat            string `json:"-"`
	Version         int64  `json:"-"`
	chatPin         *local.ControlPin
	controlVersion  int64
	deliveryVersion int64
}

func (e *Engine) monitorRunChat(ctx context.Context, view MonitorRunView) (string, *local.ControlPin, bool, error) {
	binding, err := e.EpicRunBinding(ctx, view.Run.ID)
	if err != nil {
		return "", nil, false, err
	}
	if binding != nil {
		if binding.Host != "codex-app" || !ValidCodexChatID(binding.ChatID) {
			return "", nil, false, nil
		}
		epic, snapshot, err := e.readEpic(ctx, binding.OrchestratorID)
		if err != nil {
			return "", nil, false, err
		}
		task := epic.Tasks[binding.TaskID]
		if (epic.Status != "active" && epic.Status != "paused") || task == nil || task.RunID != view.Run.ID ||
			task.Confirmation != nil || task.ClosedReason != "" || task.Chat == nil ||
			task.Chat.Status != "ready" || task.Chat.ID != binding.ChatID {
			return binding.ChatID, nil, false, nil
		}
		return binding.ChatID, &local.ControlPin{Key: epicKey(binding.OrchestratorID), Version: snapshot.Version}, true, nil
	}
	chat, found := strings.CutPrefix(view.ChatURL, "codex://threads/")
	if view.LaunchHost != "codex-app" || !found || !ValidCodexChatID(chat) {
		return "", nil, false, nil
	}
	return chat, nil, true, nil
}

func decodeMonitorDraftMR(body []byte) (MonitorMRApproval, bool) {
	var mr struct {
		Draft        bool   `json:"draft"`
		Head         string `json:"head_commit"`
		SourceBranch string `json:"source_branch"`
		Target       struct {
			Repository string `json:"canonical_id"`
			Provider   string `json:"provider_ref"`
			Branch     string `json:"branch"`
		} `json:"target"`
		Published struct {
			Head string `json:"remote_commit"`
			IID  int64  `json:"mr_iid"`
			URL  string `json:"mr_url"`
		} `json:"published"`
	}
	if json.Unmarshal(body, &mr) != nil || !mr.Draft || mr.Target.Provider != "gitlab" ||
		mr.Published.IID < 1 || mr.Head != mr.Published.Head || !monitorMRSHA.MatchString(mr.Head) ||
		!monitorMRRef.MatchString(mr.SourceBranch) || !monitorMRRef.MatchString(mr.Target.Branch) ||
		!monitorMRRepo.MatchString(mr.Target.Repository) || len(mr.Target.Repository) > 400 {
		return MonitorMRApproval{}, false
	}
	want := "https://" + mr.Target.Repository + "/-/merge_requests/" + strconv.FormatInt(mr.Published.IID, 10)
	parsed, err := url.Parse(want)
	if err != nil || parsed.Hostname() == "" || parsed.Host != parsed.Hostname() || mr.Published.URL != want {
		return MonitorMRApproval{}, false
	}
	return MonitorMRApproval{URL: want, IID: mr.Published.IID, SourceBranch: mr.SourceBranch,
		TargetBranch: mr.Target.Branch, Head: mr.Head}, true
}

type monitorMRDelivery struct {
	Status string `json:"status"`
	Run    string `json:"run_id"`
	Review string `json:"review"`
	URL    string `json:"url"`
	Head   string `json:"head"`
}

func (e *Engine) MonitorMRApprovalFor(ctx context.Context, view MonitorRunView) (*MonitorMRApproval, error) {
	run, version := view.Run, view.RunVersion
	if !run.terminal() || run.Settled == nil || run.Outcome == nil || *run.Outcome != "succeeded" || run.HasUnresolvedEffects {
		return nil, nil
	}
	control, controlVersion, err := e.Control(ctx)
	if err != nil {
		return nil, err
	}
	chat, pin, chatReady, err := e.monitorRunChat(ctx, view)
	if err != nil || chat == "" {
		return nil, err
	}
	mayRequest := chatReady && (controlVersion == 0 || control.allows(e.owner, "project", e.Config.ID, ControlOperationApprove))
	var candidate *MonitorMRApproval
	seen := map[ArtifactRef]bool{}
	for _, step := range run.Steps {
		if step.Status != "completed" || step.Verdict != "pass" {
			continue
		}
		for _, ref := range step.Outputs {
			if seen[ref] {
				continue
			}
			seen[ref] = true
			meta, err := e.artifactMetadata(ref)
			if err != nil {
				return nil, err
			}
			if meta.Format != "json" || meta.SchemaRef == nil || !strings.HasSuffix(meta.SchemaRef.ID, ":schema/merge-request") ||
				meta.Producer["kind"] != "step" || meta.Producer["run_id"] != run.ID || meta.Producer["step_instance_id"] != step.ID {
				continue
			}
			if meta.SizeBytes > 1<<20 {
				return nil, nil
			}
			_, body, err := e.Artifact(ref)
			if err != nil {
				return nil, err
			}
			mr, valid := decodeMonitorDraftMR(body)
			if !valid || candidate != nil && *candidate != mr {
				return nil, nil
			}
			candidate = &mr
		}
	}
	if candidate == nil {
		return nil, nil
	}
	candidate.Chat, candidate.Version = chat, version
	candidate.chatPin, candidate.controlVersion = pin, controlVersion
	candidate.Review = derivedID("mr-review", e.Installation.ID, run.ID, strconv.FormatInt(version, 10),
		chat, candidate.URL, candidate.Head, candidate.SourceBranch, candidate.TargetBranch)
	candidate.Status = "ready"
	state, err := e.Store.ReadAuthority(ctx, monitorMRDeliveryKey(run.ID, *candidate))
	if errors.Is(err, local.ErrNotFound) {
		if !mayRequest {
			return nil, nil
		}
		return candidate, nil
	}
	if err != nil {
		return nil, err
	}
	candidate.deliveryVersion = state.Version
	var delivery monitorMRDelivery
	if err := json.Unmarshal(state.Data, &delivery); err != nil || delivery.Run != run.ID ||
		delivery.URL != candidate.URL || delivery.Head != candidate.Head {
		return nil, local.ErrIntegrity
	}
	candidate.Status = delivery.Status
	if !mayRequest && candidate.CanRequest() {
		return nil, nil
	}
	return candidate, nil
}

func (mr MonitorMRApproval) CanRequest() bool { return mr.Status == "ready" || mr.Status == "retry" }

func monitorMRDeliveryKey(runID string, mr MonitorMRApproval) string {
	return epicAuthorityKey("monitor_mr_approval", runID+"\x00"+mr.URL+"\x00"+mr.Head)
}

// ReserveMonitorMRApproval checks the exact Run again and claims its delivery
// before the caller queues it. An interrupted delivery remains reserved.
func (e *Engine) ReserveMonitorMRApproval(ctx context.Context, runID, review string) (*MonitorMRApproval, error) {
	view, err := e.MonitorView(ctx, runID)
	if err != nil {
		return nil, err
	}
	mr, err := e.MonitorMRApprovalFor(ctx, view)
	if err != nil {
		return nil, err
	}
	if mr == nil || mr.Review != review {
		return nil, fault("monitor_mr_changed", "merge request, Run or chat changed")
	}
	if !mr.CanRequest() {
		return nil, fault("monitor_mr_already_requested", "an approval delivery is already recorded")
	}
	return mr, e.recordMonitorMRDelivery(ctx, runID, *mr, "dispatching", mr.deliveryVersion)
}

func (e *Engine) FinishMonitorMRApproval(ctx context.Context, runID string, mr MonitorMRApproval, status string) error {
	return e.recordMonitorMRDelivery(ctx, runID, mr, status, mr.deliveryVersion+1)
}

func (e *Engine) recordMonitorMRDelivery(ctx context.Context, runID string, mr MonitorMRApproval, status string, expected int64) error {
	if status != "dispatching" && status != "queued" && status != "unknown" && status != "retry" {
		return fault("monitor_mr_delivery_invalid", "unknown merge request approval delivery state")
	}
	key := monitorMRDeliveryKey(runID, mr)
	data, err := canonicalState(monitorMRDelivery{Status: status, Run: runID, Review: mr.Review, URL: mr.URL, Head: mr.Head})
	if err != nil {
		return err
	}
	cmd := local.AuthorityCommand{ID: newID("command"), Actor: e.owner, Key: key,
		Payload: data, ExpectedVersion: &expected}
	if status == "dispatching" {
		cmd.RunPins = []local.RunPin{{ID: runID, Version: mr.Version}}
		cmd.AuthorityGuards = []local.AuthorityGuard{monitorMRPin(AuthorityControlKey, mr.controlVersion)}
		if pin := mr.chatPin; pin != nil {
			cmd.AuthorityGuards = append(cmd.AuthorityGuards, monitorMRPin(pin.Key, pin.Version))
		}
	}
	result, err := e.Store.ApplyAuthority(ctx, cmd, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
		return local.AuthorityChange{Data: data, Result: data}, nil
	})
	if err != nil {
		return err
	}
	if result.Receipt.Rejection != nil {
		return result.Receipt.Rejection
	}
	return nil
}

func monitorMRPin(key string, version int64) local.AuthorityGuard {
	return local.AuthorityGuard{Key: key, Check: func(snapshot local.AuthoritySnapshot) error {
		if snapshot.Version != version {
			return local.Reject("monitor_mr_changed", "authority or chat changed before the approval was recorded")
		}
		return nil
	}}
}
