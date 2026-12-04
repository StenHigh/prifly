package main

import (
	"flag"
	"strings"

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

func (name projectRunName) resolve(project string) (string, error) {
	if name.explicit != "" || name.epicID == "" {
		return name.explicit, nil
	}
	number := name.number
	if digits, ok := strings.CutPrefix(name.epicID, "default-"); ok &&
		digits != "" && !strings.ContainsFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) {
		number = digits
	}
	if number == "" {
		number = name.epicID
	}
	return prifly.NormalizeRunName(strings.TrimSpace(project) + " Epic: " + number)
}

// Keep the existing summary schema and digest for launches without a name.
func (name projectRunName) review(summary projectLaunchSummary, enabled bool, stages map[string][]string, limits map[string]int64, title string) (string, error) {
	digest, err := projectCallExtensionReview(summary, enabled, stages, limits)
	if err != nil || title == "" {
		return digest, err
	}
	return projectReviewDigest(map[string]string{
		"launch_digest": digest, "run_name": title, "epic_id": name.epicID, "epic_number": name.number,
	})
}
