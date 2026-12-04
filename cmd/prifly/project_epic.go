package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/stenhigh/prifly/internal/local"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func (c *cli) projectEpic(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("project epic requires open, show, chat-name, set-parallelism, command, answer or host")
	}
	operation := args[0]
	flags := flags("project epic " + operation)
	repository := flags.String("repository", ".", "directory that owns the shared Pri-Fly profile")
	runID := flags.String("run", "", "coordinator Run")
	commandID := flags.String("command-id", "", "stable command identity")
	file := flags.String("file", "", "versioned epic plan or command JSON")
	watch := flags.Bool("watch", false, "continue observing the epic until it settles")
	adapterPath := flags.String("adapter", "", "absolute executable implementing epic-host/1")
	allowExecution := flags.Bool("allow-execution", false, "approve the named host adapter executable")
	var parallelism int
	var expectedVersion int64
	if operation == "set-parallelism" {
		flags.IntVar(&parallelism, "parallelism", 0, "new limit for active epic tasks")
		flags.Int64Var(&expectedVersion, "expected-version", 0, "epic version returned by show")
	}
	if operation == "chat-name" {
		flags.String("epic-id", "", "source epic identifier")
		flags.String("epic-number", "", "optional display number for an epic with a non-default ID")
		flags.String("run-name", "", "explicit name of the coordinator Run and chat")
	}
	if err := parse(flags, args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("project epic takes named flags")
	}
	root, err := projectRoot(ctx, *repository)
	if err != nil {
		return err
	}
	profile, err := readProjectProfile(root)
	if err != nil {
		return err
	}
	if err := c.projectAuthority(root, profile); err != nil {
		return err
	}
	engine, err := prifly.Open(c.project, operation == "show" || operation == "chat-name")
	if err != nil {
		return err
	}
	defer engine.Close()
	switch operation {
	case "chat-name":
		return c.projectEpicChatName(ctx, engine, profile, flags)
	case "show":
		if *runID == "" {
			return usageError("epic show requires --run")
		}
		view, err := engine.EpicView(ctx, *runID)
		if err != nil {
			return err
		}
		return c.emit(view)
	case "open":
		var plan prifly.EpicPlan
		if err := readEpicJSON(root, *file, &plan); err != nil {
			return err
		}
		if _, exists := profile.HostSkillsRoots[plan.Host]; !exists {
			return refusal("epic_host_unsupported", "the host is not declared by the current Project profile")
		}
		for _, task := range plan.Tasks {
			for _, candidate := range task.Launches {
				launch, exists := profile.Launches[candidate]
				if !exists || launch.Kind != "workflow" {
					return refusal("epic_launch_incompatible", "undeclared workflow launch "+candidate)
				}
			}
		}
		result, err := engine.OpenEpic(ctx, *commandID, plan)
		return c.emitEpicReceipt(result, err)
	case "set-parallelism":
		if *runID == "" || *commandID == "" || expectedVersion < 1 {
			return usageError("epic set-parallelism requires --run, --parallelism, --expected-version and --command-id")
		}
		result, err := engine.SetEpicParallelism(ctx, prifly.EpicParallelismCommand{
			SchemaVersion: prifly.EpicParallelismCommandVersion, OrchestratorID: *runID,
			CommandID: *commandID, ExpectedVersion: expectedVersion, Parallelism: parallelism,
		})
		return c.emitEpicReceipt(result, err)
	case "command":
		return c.applyEpicCommand(ctx, engine, root, *file)
	case "answer":
		var answer prifly.EpicAnswer
		if err := readEpicJSON(root, *file, &answer); err != nil {
			return err
		}
		result, err := engine.AnswerEpic(ctx, answer)
		if err != nil {
			return err
		}
		if result.Receipt.Rejection != nil {
			return recordedRejection(result.Receipt.Rejection, result.Receipt.ID)
		}
		return c.emit(result.Receipt)
	case "host":
		if *runID == "" {
			return usageError("epic host requires --run")
		}
		adapter, err := newEpicHostAdapter(*adapterPath, root, *allowExecution)
		if err != nil {
			return err
		}
		var view prifly.EpicView
		if *watch {
			var observe func(context.Context) error
			if adapter != nil {
				observe = func(ctx context.Context) error {
					_, err := c.tickEpicHost(ctx, engine, *runID, adapter, false)
					if epicHostStateChanged(err) {
						return nil
					}
					return err
				}
			}
			view, err = engine.WatchEpic(ctx, *runID, observe)
		} else {
			view, err = c.tickEpicHost(ctx, engine, *runID, adapter, true)
			if epicHostStateChanged(err) {
				view, err = engine.EpicView(ctx, *runID)
			}
		}
		if err != nil {
			return err
		}
		return c.emit(view)
	default:
		return usageError("project epic requires open, show, chat-name, set-parallelism, command, answer or host")
	}
}

func (c *cli) applyEpicCommand(ctx context.Context, engine *prifly.Engine, root, file string) error {
	var data json.RawMessage
	if err := readEpicJSON(root, file, &data); err != nil {
		return err
	}
	var version struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(data, &version); err != nil {
		return refusal("epic_command_invalid", err.Error())
	}
	if version.SchemaVersion == prifly.EpicBindRunVersion {
		if err := prifly.ValidatePublicSchema("EpicCommandV2", data); err != nil {
			return refusal("epic_command_invalid", err.Error())
		}
		var command prifly.EpicBindRunCommand
		if err := decodeEpicJSON(data, &command); err != nil {
			return err
		}
		result, err := engine.BindEpicRun(ctx, command)
		return c.emitEpicReceipt(result, err)
	}
	var command prifly.EpicCommand
	if err := decodeEpicJSON(data, &command); err != nil {
		return err
	}
	result, err := engine.ApplyEpic(ctx, command)
	return c.emitEpicReceipt(result, err)
}

func readEpicJSON(root, file string, value any) error {
	if file == "" {
		return usageError("an epic plan or command requires --file")
	}
	data, err := readFile(projectRequestFile(root, file), prifly.MaxDefinitionBytes)
	if err != nil {
		return err
	}
	return decodeEpicJSON(data, value)
}

func decodeEpicJSON(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return refusal("epic_command_invalid", err.Error())
	}
	var second json.RawMessage
	if err := decoder.Decode(&second); !errors.Is(err, io.EOF) {
		return refusal("epic_command_invalid", "expected one JSON document")
	}
	return nil
}

func (c *cli) emitEpicReceipt(result local.AuthorityApplyResult, err error) error {
	if err != nil {
		return err
	}
	if result.Receipt.Rejection != nil {
		return recordedRejection(result.Receipt.Rejection, result.Receipt.ID)
	}
	return c.emit(result.Receipt)
}
