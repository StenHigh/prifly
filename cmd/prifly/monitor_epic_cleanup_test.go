package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stenhigh/prifly/internal/local"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

func TestFullEpicCleanupThroughMaintenance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	coordinator := monitorFixture(t, root)
	e, err := prifly.Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.Drive(ctx, coordinator); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	gitFixture(t, repo, "init", "--initial-branch=main")
	gitFixture(t, repo, "commit", "--allow-empty", "-m", "base")
	claim, err := e.ClaimWorktree(ctx, prifly.ClaimRequest{CommandID: "command:epic-claim", Repository: repo, OwnerID: coordinator})
	if err != nil {
		t.Fatal(err)
	}
	claim.RunID = coordinator
	worktree, err := e.ClaimWorkspacePath(claim)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(coordinator))
	key := hex.EncodeToString(sum[:])
	epicKey := "epic:x" + key[:31] + ":x" + key[31:62] + ":x" + key[62:]
	epic := prifly.Epic{
		SchemaVersion: prifly.EpicStateVersion, AuthorityID: e.Installation.ID, ProjectID: e.Config.ID, Status: "succeeded",
		Plan:  prifly.EpicPlan{OrchestratorRunID: coordinator, Parallelism: 1, Tasks: []prifly.EpicTaskDefinition{{ID: "done"}}},
		Tasks: map[string]*prifly.EpicTaskState{"done": {}},
	}
	for key, state := range map[string]any{
		epicKey: epic,
		prifly.AuthorityClaimsKey: prifly.ClaimRecord{
			SchemaVersion: prifly.AuthorityClaimsVersion, AuthorityID: e.Installation.ID, Claims: []prifly.WorktreeClaim{claim},
		},
	} {
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		result, err := e.Store.ApplyAuthority(ctx, local.AuthorityCommand{ID: "seed:" + key, Actor: "fixture", Key: key, Payload: data}, func(local.AuthoritySnapshot) (local.AuthorityChange, error) {
			return local.AuthorityChange{Data: data}, nil
		})
		if err != nil || result.Receipt.Rejection != nil {
			t.Fatalf("seed: %v, %+v", err, result.Receipt.Rejection)
		}
	}
	e.Close()

	const address = "127.0.0.1:7781"
	origin := "http://" + address
	source := monitorSourceID(root)
	catalog := newMonitorCatalog(t.TempDir(), []string{root})
	catalog.add(root)
	catalog.refresh(ctx)
	serve := monitorHost(address)(monitorMux(catalog))
	var credential struct {
		Token string `json:"token"`
	}
	request := func(method, route, origin, token string, values map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, route, bytes.NewReader(body))
		req.Host = address
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-PriFly-Maintenance", token)
		response := httptest.NewRecorder()
		serve.ServeHTTP(response, req)
		return response
	}
	readToken := func() {
		t.Helper()
		response := request(http.MethodGet, "/api/maintenance-token", "", "", nil)
		if err := json.Unmarshal(response.Body.Bytes(), &credential); err != nil {
			t.Fatal(err)
		}
	}
	post := func(fields map[string]string, expected int, output any) {
		t.Helper()
		if fields["source"] == "" {
			fields["source"] = source
		}
		response := request(http.MethodPost, "/api/maintenance", origin, credential.Token, fields)
		if response.Code != expected {
			t.Fatalf("%s returned %d: %s", fields["action"], response.Code, response.Body)
		}
		if output != nil {
			if err := json.Unmarshal(response.Body.Bytes(), output); err != nil {
				t.Fatal(err)
			}
		}
	}
	readToken()
	fields := map[string]string{"action": "epic-preview", "source": source, "run": coordinator}
	if response := request(http.MethodPost, "/api/maintenance", "http://different.invalid", credential.Token, fields); response.Code != http.StatusForbidden {
		t.Fatal("foreign Origin reached epic preview", response.Code)
	}
	if response := request(http.MethodPost, "/api/maintenance", origin, "wrong", fields); response.Code != http.StatusForbidden {
		t.Fatal("wrong token reached epic preview", response.Code)
	}
	post(map[string]string{"action": "epic-preview", "source": "unknown", "run": coordinator}, http.StatusNotFound, nil)

	var preview prifly.EpicCleanupPreview
	post(fields, http.StatusOK, &preview)
	if len(preview.Blocked) != 0 || len(preview.Worktrees) != 1 || preview.Worktrees[0].Path != worktree || len(preview.Runs) != 1 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if err := os.WriteFile(filepath.Join(worktree, "local"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	fields = map[string]string{"action": "epic-delete", "run": coordinator, "digest": preview.Digest}
	post(fields, http.StatusConflict, nil)
	if err := os.Remove(filepath.Join(worktree, "local")); err != nil {
		t.Fatal(err)
	}
	// Ignore the successful response and rebuild the Full handler.
	post(fields, http.StatusOK, nil)
	catalog = newMonitorCatalog(t.TempDir(), []string{root})
	catalog.add(root)
	catalog.refresh(ctx)
	serve = monitorHost(address)(monitorMux(catalog))
	readToken()
	var operation prifly.EpicCleanupOperation
	post(map[string]string{"action": "epic-status", "operation": preview.Operation}, http.StatusOK, &operation)
	if operation.Status != "completed" || len(operation.DeletedRuns) != 1 || operation.DeletedRuns[0] != coordinator ||
		len(operation.Worktrees) != 1 || operation.Worktrees[0].Status != "removed" {
		t.Fatalf("missing report after restart: %+v", operation)
	}
	if strings.Contains(gitFixture(t, repo, "worktree", "list", "--porcelain"), worktree) {
		t.Fatal("Git still lists the removed worktree")
	}
	gitFixture(t, repo, "show-ref", "--verify", "refs/heads/"+claim.Branch)
	if response := request(http.MethodGet, "/api/runs", "", "", nil); strings.Contains(response.Body.String(), coordinator) {
		t.Fatal("monitor still lists the deleted Run")
	}
}
