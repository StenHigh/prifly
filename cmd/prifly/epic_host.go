package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/stenhigh/prifly/internal/local"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

type epicHostAdapter struct {
	executable string
	repository string
}

func epicHostStateChanged(err error) bool {
	switch err := err.(type) {
	case *prifly.Fault:
		return err.Code == "epic_version_conflict" || err.Code == "epic_read_changed"
	case *local.Rejection:
		return err.Code == "version_conflict" || err.Code == "runs_changed" || err.Code == "epic_capacity_unavailable"
	default:
		return false
	}
}

func (adapter epicHostAdapter) request(ctx context.Context, request prifly.EpicHostRequest) (prifly.EpicHostReply, error) {
	input, err := json.Marshal(request)
	if err != nil {
		return prifly.EpicHostReply{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	process := exec.CommandContext(ctx, adapter.executable)
	process.Dir, process.Stdin = adapter.repository, bytes.NewReader(input)
	// Collect only the promised small protocol reply. Ordinary diagnostics
	// must stay on stderr, where they cannot become authority input.
	var output boundedEpicReply
	process.Stdout = &output
	if err := process.Run(); err != nil {
		return prifly.EpicHostReply{}, fmt.Errorf("epic adapter %s: %w", request.Action, err)
	}
	var reply prifly.EpicHostReply
	decoder := json.NewDecoder(bytes.NewReader(output.buffer.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&reply); err != nil || reply.SchemaVersion != prifly.EpicHostVersion {
		return prifly.EpicHostReply{}, refusal("epic_host_unsupported", "adapter did not answer the declared host protocol")
	}
	return reply, nil
}

type boundedEpicReply struct{ buffer bytes.Buffer }

func (b *boundedEpicReply) Write(content []byte) (int, error) {
	if b.buffer.Len()+len(content) > 1<<20 {
		return 0, fmt.Errorf("epic host reply exceeds 1 MiB")
	}
	return b.buffer.Write(content)
}

func newEpicHostAdapter(path, root string, allowed bool) (*epicHostAdapter, error) {
	if path == "" {
		return nil, nil
	}
	if !allowed || !filepath.IsAbs(path) {
		return nil, usageError("epic host --adapter requires an absolute executable path and --allow-execution")
	}
	return &epicHostAdapter{executable: path, repository: root}, nil
}

func (c *cli) tickEpicHost(ctx context.Context, engine *prifly.Engine, runID string, adapter *epicHostAdapter, drive bool) (prifly.EpicView, error) {
	if adapter == nil {
		return engine.TickEpic(ctx, runID)
	}
	// The lock only coordinates external dispatchers. Authority still checks
	// the exact current epic version at every command and Run admission.
	lock, err := engine.LockNamedProjectLaunch("epic-host:" + runID)
	if err != nil {
		return prifly.EpicView{}, err
	}
	defer lock.Close()

	view, err := engine.EpicView(ctx, runID)
	if err != nil {
		return view, err
	}
	reply, err := adapter.request(ctx, prifly.EpicHostRequest{SchemaVersion: prifly.EpicHostVersion, Action: "hello", Epic: view})
	if err != nil {
		return view, err
	}
	if reply.Status != "ready" || reply.Host != view.Host {
		return view, refusal("epic_host_unsupported", "adapter host does not match the approved epic")
	}
	// Perform one external action per snapshot. A subsequent tick re-reads
	// the entire view before asking the adapter to do anything else.
	for i := range view.Tasks {
		task := &view.Tasks[i]
		if task.Status == "ready" && view.Status == "active" {
			return c.dispatchEpicChat(ctx, engine, view, task, adapter)
		}
		if task.Status == "opening_chat" || task.State.Chat != nil && task.State.Chat.Status == "unknown" {
			next, err := c.settleEpicChat(ctx, engine, view, task, adapter, "find-chat")
			if err != nil || next.Version != view.Version {
				return next, err
			}
		}
		if task.Pending != nil && task.State.Chat != nil && (view.Status == "active" || view.Status == "paused") {
			answer, err := adapter.request(ctx, prifly.EpicHostRequest{SchemaVersion: prifly.EpicHostVersion, Action: "read-answer", Epic: view, TaskID: task.Definition.ID})
			if err != nil {
				return view, err
			}
			if answer.Answer == nil {
				continue
			}
			recorded, err := engine.AnswerEpic(ctx, *answer.Answer)
			if err := epicAnswerReceipt(recorded, err); err != nil {
				return view, err
			}
			return engine.EpicView(ctx, runID)
		}
		if view.Status == "active" && task.State.Chat != nil && (task.Status == "choosing_workflow" || task.Status == "working") {
			if task.State.Chat.Status == "waiting_capacity" {
				_, err := applyEpicHostCommand(ctx, engine, view, task.Definition.ID, "resume-launch", task.State.Chat.OperationID,
					"", "", "resume a reconciled chat after an epic slot became available")
				if err != nil {
					return view, err
				}
				return engine.EpicView(ctx, runID)
			}
			// Adapters can wake the existing conversation for an authorized
			// launch or assisted handoff. They never supply a new graph.
			_, err := adapter.request(ctx, prifly.EpicHostRequest{SchemaVersion: prifly.EpicHostVersion, Action: "wake-chat", Epic: view, TaskID: task.Definition.ID})
			if err != nil {
				return view, err
			}
		}
	}
	if drive {
		return engine.TickEpic(ctx, runID)
	}
	return view, nil
}

func (c *cli) dispatchEpicChat(ctx context.Context, engine *prifly.Engine, view prifly.EpicView, task *prifly.EpicTaskView, adapter *epicHostAdapter) (prifly.EpicView, error) {
	id := "epic-chat:" + projectBytesDigest([]byte(view.OrchestratorID+"\x00"+task.Definition.ID+"\x00"+strconv.FormatInt(view.Version, 10)))
	_, err := applyEpicHostCommand(ctx, engine, view, task.Definition.ID, "open-chat", id, "", "", "")
	if err != nil {
		return view, err
	}
	current, err := engine.EpicView(ctx, view.OrchestratorID)
	if err != nil {
		return view, err
	}
	for i := range current.Tasks {
		if current.Tasks[i].Definition.ID == task.Definition.ID {
			return c.settleEpicChat(ctx, engine, current, &current.Tasks[i], adapter, "open-chat")
		}
	}
	return view, local.ErrIntegrity
}

func (c *cli) settleEpicChat(ctx context.Context, engine *prifly.Engine, view prifly.EpicView, task *prifly.EpicTaskView, adapter *epicHostAdapter, action string) (prifly.EpicView, error) {
	reply, err := adapter.request(ctx, prifly.EpicHostRequest{SchemaVersion: prifly.EpicHostVersion, Action: action, Epic: view, TaskID: task.Definition.ID})
	operation := task.State.Chat.OperationID
	switch {
	case err != nil:
		if task.State.Chat.Status == "opening" {
			_, recordErr := applyEpicHostCommand(ctx, engine, view, task.Definition.ID, "chat-unknown", operation, "", "", "")
			if recordErr != nil {
				return view, recordErr
			}
		}
		return view, err
	case reply.Status == "found" && reply.ChatID != "":
		_, err = applyEpicHostCommand(ctx, engine, view, task.Definition.ID, "chat-created", operation, reply.ChatID, reply.ChatURL, "")
	case reply.Status == "absent" && reply.Reason != "":
		_, err = applyEpicHostCommand(ctx, engine, view, task.Definition.ID, "chat-not-created", operation, "", "", reply.Reason)
	case reply.Status == "unknown" && task.State.Chat.Status == "opening":
		_, err = applyEpicHostCommand(ctx, engine, view, task.Definition.ID, "chat-unknown", operation, "", "", "")
	case reply.Status != "unknown":
		return view, refusal("epic_host_unsupported", "adapter returned an invalid chat result")
	}
	if err != nil {
		return view, err
	}
	return engine.EpicView(ctx, view.OrchestratorID)
}

func applyEpicHostCommand(ctx context.Context, engine *prifly.Engine, view prifly.EpicView, task, action, operation, chatID, chatURL, reason string) (local.AuthorityApplyResult, error) {
	// A Run can change the read cut and invalidate a command's pins without
	// changing the epic version or the external chat operation.
	revision := strconv.FormatInt(view.Version, 10) + "\x00" + strconv.FormatInt(view.Cut, 10)
	command := prifly.EpicCommand{SchemaVersion: prifly.EpicCommandVersion, OrchestratorID: view.OrchestratorID,
		Action: action, TaskID: task, ExpectedVersion: view.Version, OperationID: operation,
		ChatID: chatID, ChatURL: chatURL, Reason: reason,
		CommandID: "epic-host:" + projectBytesDigest([]byte(action+"\x00"+operation+"\x00"+revision))}
	result, err := engine.ApplyEpic(ctx, command)
	if err == nil && result.Receipt.Rejection != nil {
		err = recordedRejection(result.Receipt.Rejection, result.Receipt.ID)
	}
	return result, err
}

func epicAnswerReceipt(result local.ApplyResult, err error) error {
	if err == nil && result.Receipt.Rejection != nil {
		err = recordedRejection(result.Receipt.Rejection, result.Receipt.ID)
	}
	return err
}
