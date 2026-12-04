package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

const (
	monitorGitLabPollInterval = 15 * time.Second
	monitorGitLabTimeout      = 5 * time.Second
	monitorGitLabMaxActive    = 4
	monitorGitLabMaxChecks    = 128
)

type monitorGitLabMR struct {
	url, sourceBranch, targetBranch, head string
	iid                                   int64
}

type monitorGitLabCheck struct {
	checked time.Time
	pending bool
	merged  bool
}

type monitorGitLab struct {
	ctx      context.Context
	glab     string
	host     string
	interval time.Duration
	mu       sync.Mutex
	active   int
	checks   map[monitorGitLabMR]monitorGitLabCheck
}

func newMonitorGitLab(ctx context.Context, glab, host string) *monitorGitLab {
	if !filepath.IsAbs(glab) {
		return nil
	}
	host = strings.TrimSpace(host)
	if host == "" {
		host = "gitlab.com"
	}
	// The operator's GitLab host is fixed at startup. An artifact cannot
	// select a destination for the authenticated CLI.
	endpoint := host
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.Host != parsed.Hostname() ||
		parsed.User != nil || parsed.Path != "" && parsed.Path != "/" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil
	}
	return &monitorGitLab{ctx: ctx, glab: glab, host: parsed.Host, interval: monitorGitLabPollInterval,
		checks: make(map[monitorGitLabMR]monitorGitLabCheck)}
}

func (g *monitorGitLab) merged(mr *prifly.MonitorMRApproval) bool {
	if g == nil || mr.Status != "queued" && mr.Status != "unknown" && mr.Status != "dispatching" {
		return false
	}
	address, err := url.Parse(mr.URL)
	if err != nil || address.Scheme != "https" || !strings.EqualFold(address.Host, g.host) {
		return false
	}
	path, iid, ok := strings.Cut(strings.TrimPrefix(address.Path, "/"), "/-/merge_requests/")
	if !ok || path == "" || iid != strconv.FormatInt(mr.IID, 10) {
		return false
	}
	endpoint := "projects/" + url.PathEscape(path) + "/merge_requests/" + iid
	key := monitorGitLabMR{url: mr.URL, sourceBranch: mr.SourceBranch, targetBranch: mr.TargetBranch, head: mr.Head, iid: mr.IID}

	g.mu.Lock()
	defer g.mu.Unlock()
	check, found := g.checks[key]
	if check.merged {
		return true
	}
	if check.pending || time.Since(check.checked) < g.interval ||
		g.active >= monitorGitLabMaxActive || g.ctx.Err() != nil {
		return false
	}
	if !found && len(g.checks) >= monitorGitLabMaxChecks {
		var oldest monitorGitLabMR
		var oldestAt time.Time
		for candidate, previous := range g.checks {
			if !previous.pending && (oldestAt.IsZero() || previous.checked.Before(oldestAt)) {
				oldest, oldestAt = candidate, previous.checked
			}
		}
		delete(g.checks, oldest)
	}
	g.active++
	g.checks[key] = monitorGitLabCheck{pending: true}
	go g.checkMerge(key, endpoint)
	return false
}

func (g *monitorGitLab) checkMerge(key monitorGitLabMR, endpoint string) {
	ctx, cancel := context.WithTimeout(g.ctx, monitorGitLabTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, g.glab, "api", "--method", "GET", "--hostname", g.host, endpoint)
	cmd.WaitDelay = time.Second
	output := &boundedBuffer{limit: 2 << 20}
	cmd.Stdout = output
	success := cmd.Run() == nil && output.dropped == 0 && key.confirmsMerge(output.data)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.checks[key] = monitorGitLabCheck{checked: time.Now(), merged: success}
	g.active--
}

func (mr monitorGitLabMR) confirmsMerge(body []byte) bool {
	var result struct {
		URL          string `json:"web_url"`
		IID          int64  `json:"iid"`
		State        string `json:"state"`
		Head         string `json:"sha"`
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		DiffRefs     struct {
			Head string `json:"head_sha"`
		} `json:"diff_refs"`
	}
	return json.Unmarshal(body, &result) == nil &&
		result.State == "merged" && result.URL == mr.url && result.IID == mr.iid &&
		result.Head == mr.head && result.DiffRefs.Head == mr.head &&
		result.SourceBranch == mr.sourceBranch && result.TargetBranch == mr.targetBranch
}
