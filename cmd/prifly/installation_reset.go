package main

import (
	"context"
	"os"
	"path/filepath"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func (c *cli) resetLocalInstallation(ctx context.Context, args []string) error {
	f := flags("reset")
	fullForce := f.Bool("full-force", false, "review all of this user's local Pri-Fly Authorities")
	confirm := f.String("confirm", "", "exact digest of the reviewed reset preview")
	resume := f.String("resume", "", "resume a pending confirmed reset by its operation id")
	var roots stringsFlag
	f.Var(&roots, "scan-root", "additional root to search for Authorities (repeatable)")
	if err := parse(f, args); err != nil {
		return err
	}
	if !*fullForce || c.projectExplicit || c.format == "csv" || (*resume != "" && len(roots) != 0) {
		return usageError("reset requires --full-force, applies to the current user, and accepts scan roots only before an operation starts" + acceptedForm("reset"))
	}
	userDir, err := priflyUserDir()
	if err != nil {
		return err
	}
	legacy, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	userDir, err = resetUserPath(userDir)
	if err != nil {
		return err
	}
	legacy, err = resetUserPath(filepath.Join(legacy, "Pri-Fly"))
	if err != nil {
		return err
	}
	opts := prifly.InstallationResetOptions{
		UserDir: userDir, LegacyDir: legacy, ScanRoots: roots, Confirm: *confirm, Resume: *resume,
	}
	view, err := prifly.ResetLocalInstallation(ctx, opts)
	if view.SchemaVersion != "" {
		if view.Status == "preview" && len(view.Blockers) > 0 {
			view.Status = "blocked"
		}
		if emitErr := c.emit(view); emitErr != nil {
			return emitErr
		}
	}
	return err
}

// Resolve aliases in the home or config directory while leaving the Pri-Fly
// directory itself for reset's ownership and symlink checks.
func resetUserPath(path string) (string, error) {
	parent := filepath.Dir(path)
	resolved, err := canonicalProjectPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}

func lockAuthorityRegistration() (*os.File, error) {
	dir, err := priflyUserDir()
	if err != nil {
		return nil, err
	}
	dir, err = resetUserPath(dir)
	if err != nil {
		return nil, err
	}
	return prifly.LockLocalInstallation(dir, false)
}
