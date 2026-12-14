package main

import (
	"context"
	"flag"
	"strings"

	"github.com/stenhigh/prifly/internal/projectwire"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

type projectRunName struct {
	explicit string
	epicID   string
	number   string
}

func readProjectRunName(flags *flag.FlagSet) (projectRunName, error) {
	var name projectRunName
	var err error
	flags.Visit(func(option *flag.Flag) {
		if err != nil {
			return
		}
		var target *string
		switch option.Name {
		case "run-name":
			target = &name.explicit
		case "epic-id":
			target = &name.epicID
		case "epic-number":
			target = &name.number
		default:
			return
		}
		*target, err = prifly.NormalizeRunName(option.Value.String())
	})
	if err == nil && name.number != "" && name.epicID == "" {
		err = usageError("--epic-number requires --epic-id")
	}
	return name, err
}

func (name projectRunName) resolve(project, projectID string) (runName, epicName string, err error) {
	if name.epicID == "" {
		return name.explicit, "", nil
	}
	if strings.TrimSpace(project) == "" {
		project = projectID
	}
	suffix := " Epic: " + prifly.EpicDisplayNumber(name.epicID, name.number)
	automatic := strings.TrimSpace(project) + suffix
	if name.explicit == "" {
		runName, err = prifly.NormalizeRunName(automatic)
		return runName, runName, err
	}
	epicName, err = prifly.NormalizeEpicLaunchName(automatic)
	if err != nil {
		// Keep the explicit Run name and a usable project label for task chats.
		epicName, err = prifly.NormalizeEpicLaunchName(projectID + suffix)
	}
	return name.explicit, epicName, err
}

func (c *cli) projectEpicChatName(ctx context.Context, engine *prifly.Engine, profile projectProfile, flags *flag.FlagSet) error {
	options, err := readProjectRunName(flags)
	if err != nil {
		return err
	}
	if options.epicID == "" {
		return usageError("epic chat-name requires --epic-id")
	}
	if err := engine.MonitorAccess(ctx); err != nil {
		return err
	}
	name, _, err := options.resolve(profile.Title, engine.Config.ID)
	if err != nil {
		return err
	}
	return c.emit(projectwire.EpicChatName{SchemaVersion: projectwire.EpicChatNameVersion,
		AuthorityID: engine.Installation.ID, Name: name})
}

// Keep the existing summary schema and digest for launches without a name.
func (name projectRunName) review(summary projectLaunchSummary, enabled bool, stages map[string][]string, limits map[string]int64, title string, offload *prifly.TestOffload) (string, error) {
	digest, err := projectCallExtensionReview(summary, enabled, stages, limits)
	if err == nil && offload != nil {
		digest, err = projectReviewDigest(map[string]any{"launch_digest": digest, "test_offload": offload})
	}
	if err != nil || title == "" {
		return digest, err
	}
	return projectReviewDigest(map[string]string{
		"launch_digest": digest, "run_name": title, "epic_id": name.epicID, "epic_number": name.number,
	})
}
