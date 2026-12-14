package main

import prifly "github.com/stenhigh/prifly/internal/runtime"

type projectStartReceiptMode struct {
	recovery    bool
	testOffload bool
	epic        bool
	migrationID string
}

// Assemble the response before Start uses it for saved replay. The order
// preserves the precedence of the published schemas when features overlap.
func assembleProjectStartResult(result projectStartResult, compiled projectCompileResult, preflight projectPreflight, summary projectLaunchSummary, mode projectStartReceiptMode) projectStartResult {
	result.SchemaVersion = "project-start/1"
	if mode.recovery {
		result.SchemaVersion = "project-recover/1"
	}
	if preflight.Declared {
		if !mode.recovery {
			result.SchemaVersion = "project-start/2"
		}
		result.DecisionSheet = &preflight.Sheet
		if preflight.Sheet.DecisionPolicy == "autonomous" {
			blocked := prifly.DecisionsAutonomyCannotTake(&preflight.Catalog, &preflight.Sheet)
			result.AutonomyUnanswered = &blocked
		}
	}
	if compiled.AuthorPackage != nil {
		result.SchemaVersion = "project-start/3"
		result.AuthorPackage, result.BuildKey = compiled.AuthorPackage, compiled.BuildKey
		result.LaunchSummary = &summary
	}
	if result.Workspace != nil && result.Workspace.Naming != nil {
		result.SchemaVersion = "project-start/5"
	} else if result.QueueTask != nil {
		result.SchemaVersion = "project-start/4"
	}
	if compiled.Composition != nil {
		result.SchemaVersion = "project-start/6"
		if compiled.SchemaVersion == "project-compile/4" {
			result.SchemaVersion = "project-start/7"
		}
	}
	if projectSummaryHasOwnedNaming(summary) {
		result.SchemaVersion = "project-start/8"
	}
	if mode.migrationID != "" {
		result.SchemaVersion = "project-start/10"
		result.SchemaMigrationID = mode.migrationID
		result.SchemaMigrationChoice = summary.SchemaMigrationChoice
		result.LaunchSummary = &summary
	}
	if mode.epic {
		result.SchemaVersion = "project-start/11"
		result.LaunchSummary = &summary
	}
	if mode.testOffload {
		switch result.SchemaVersion {
		case "project-start/5", "project-start/6", "project-start/7", "project-start/8", "project-start/10", "project-start/11":
			result.SchemaVersion = "project-start/12"
		}
	}
	return result
}
