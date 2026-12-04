package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stenhigh/prifly/assets"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

//go:embed monitor.html
var monitorPage []byte

//go:embed monitor.css
var monitorCSS []byte

//go:embed monitor.js
var monitorJS []byte

//go:embed monitor-history.js
var monitorHistoryJS []byte

//go:embed monitor-history.css
var monitorHistoryCSS []byte

//go:embed monitor-artifacts.js
var monitorArtifactsJS []byte

//go:embed monitor-artifacts.css
var monitorArtifactsCSS []byte

//go:embed monitor-graph.js
var monitorGraphJS []byte

//go:embed monitor-family.js
var monitorFamilyJS []byte

//go:embed monitor-family.css
var monitorFamilyCSS []byte

//go:embed monitor-console.css
var monitorConsoleCSS []byte

//go:embed fonts/golos-text/GolosText.ttf
var monitorGolosFont []byte

//go:embed fonts/golos-text/OFL.txt
var monitorGolosLicense []byte

//go:embed monitor-theme.js
var monitorThemeJS []byte

// monitorAuthorityCheckInterval is how often a project-bound monitor confirms
// its authority still exists; a variable so a test need not wait five seconds.
var monitorAuthorityCheckInterval = 5 * time.Second

func (c *cli) monitor(ctx context.Context, root string, args []string) error {
	f := flags("monitor")
	scanRoot := f.String("scan-root", "", "also walk these directories for authorities, separated by the OS path-list separator; by default only registered authorities are shown")
	addr := f.String("addr", "127.0.0.1:7777", "loopback address to listen on")
	ui := f.String("ui", "full", "full monitor or read-only Light task board")
	fullURL := f.String("full-monitor-url", "http://127.0.0.1:7777/", "Light: absolute full-monitor URL")
	basePath := f.String("base-path", "/", "Light: URL path prefix")
	mapping := f.String("light-projection", "", "Light: versioned local projection mapping JSON")
	if err := parse(f, args); err != nil {
		return err
	}
	if !loopbackOnly(*addr) {
		return usageError("monitor listens on a loopback address only: what it serves is not for another machine")
	}
	if *ui != "full" && *ui != "light" {
		return usageError("ui must be full or light")
	}
	if *ui == "light" {
		options, err := parseLightOptions(*fullURL, *basePath, *mapping)
		if err != nil {
			return err
		}
		return c.light(ctx, root, *addr, *scanRoot, options)
	}
	lightOnly := false
	f.Visit(func(flag *flag.Flag) {
		if flag.Name == "full-monitor-url" || flag.Name == "base-path" || flag.Name == "light-projection" {
			lightOnly = true
		}
	})
	if lightOnly {
		return usageError("Light options require --ui light")
	}
	registry, err := monitorDirectory()
	if err != nil {
		return err
	}
	// Every authority prifly creates registers itself, so the registry is the
	// population and a disk walk finds nothing it does not already know. The
	// default walk of home, /tmp and / cost 366,999 directories a minute on
	// the owner's machine; it is now something you ask for.
	roots := []string{}
	if *scanRoot != "" {
		roots = append(roots, strings.Split(*scanRoot, string(os.PathListSeparator))...)
	}
	catalog := newMonitorCatalog(registry, roots)
	catalog.codexExecutable, _ = exec.LookPath("codex")
	if !filepath.IsAbs(catalog.codexExecutable) {
		catalog.codexExecutable = ""
	}
	catalog.add(root)
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	personal, err := openPersonalMonitor(catalog, listener.Addr().String(), os.Getenv("PRIFLY_MONITOR_PUBLIC_ORIGIN"))
	if err != nil {
		return err
	}
	glab, _ := exec.LookPath("glab")
	catalog.gitLab = newMonitorGitLab(ctx, glab, os.Getenv("GITLAB_HOST"))
	catalog.start(ctx)
	go personal.run(ctx)
	// A monitor started for one authority and no scan root is the form every
	// start spawns for itself, detached, when none is listening. Its authority
	// under /tmp was deleted with the test that made it, and the process lived
	// on for three days reading every other authority on the machine at 90%
	// CPU: nobody knew it existed to stop it. A monitor whose own authority is
	// gone has nothing left to serve; one given scan roots was asked to browse
	// and stays.
	var authorityGone atomic.Bool
	if *scanRoot == "" {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(monitorAuthorityCheckInterval):
				}
				if _, err := os.Stat(filepath.Join(root, ".prifly", "installation.json")); errors.Is(err, fs.ErrNotExist) {
					// Only stop from here; the line is written below, on the
					// goroutine that owns errout, once Serve has returned.
					authorityGone.Store(true)
					stop()
					return
				}
			}
		}()
	}
	server := &http.Server{Handler: monitorHost(listener.Addr().String())(monitorMux(catalog, personal)), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	fmt.Fprintf(c.errout, "monitor: http://%s (local monitor)\n", listener.Addr())
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if authorityGone.Load() {
		fmt.Fprintf(c.errout, "monitor: the authority at %s is gone; stopped\n", root)
	}
	return nil
}

// Only raster image bytes from an exact artifact reference are served inline.
func writeMonitorInlineImage(w http.ResponseWriter, data []byte) {
	media := http.DetectContentType(data)
	switch media {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		w.Header().Set("Content-Type", media)
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	default:
		http.Error(w, "artifact is not a supported image", http.StatusUnsupportedMediaType)
	}
}

func monitorMux(catalog *monitorCatalog, personal ...*personalMonitor) http.Handler {
	mux := http.NewServeMux()
	monitorPersonalAssets(mux)
	publicOrigin := ""
	if len(personal) > 0 && personal[0] != nil {
		publicOrigin = personal[0].origin
		mux.HandleFunc(personalPath, personal[0].serve)
	}
	monitorMaintenance(mux, catalog)
	monitorDecisionAnswer(mux, catalog, publicOrigin)
	monitorRunName(mux, catalog, publicOrigin)
	approvalToken := registerMonitorMRApproval(mux, catalog)
	write := func(w http.ResponseWriter, value any, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if err != nil {
			// The monitor answers in the same envelope every other reader gets,
			// so a refusal here reads as the refusal it is rather than as a
			// bare sentence assembled for this page alone.
			problem, _ := prifly.ProblemFor(err)
			status := http.StatusBadGateway
			if problem.Code == "run_retired" {
				status = http.StatusGone
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(problem)
			return
		}
		_ = json.NewEncoder(w).Encode(value)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(monitorPage)
	})
	for path, image := range map[string][]byte{"/monitor-logo.jpg": assets.MonitorLogo, "/monitor-hero.jpg": assets.MonitorHero} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(image)
		})
	}
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"service": "prifly-local-monitor/1", "uid": os.Geteuid(), "version": prifly.Version}, nil)
	})
	mux.HandleFunc("/monitor.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(monitorCSS)
	})
	mux.HandleFunc("/monitor-console.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(monitorConsoleCSS)
	})
	mux.HandleFunc("/fonts/golos-text/GolosText.ttf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "font/ttf")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = w.Write(monitorGolosFont)
	})
	mux.HandleFunc("/fonts/golos-text/OFL.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(monitorGolosLicense)
	})
	mux.HandleFunc("/monitor-theme.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(monitorThemeJS)
	})
	mux.HandleFunc("/monitor-history.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(monitorHistoryJS)
	})
	mux.HandleFunc("/monitor-history.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(monitorHistoryCSS)
	})
	mux.HandleFunc("/monitor-artifacts.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(monitorArtifactsJS)
	})
	mux.HandleFunc("/monitor-artifacts.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(monitorArtifactsCSS)
	})
	mux.HandleFunc("/monitor-graph.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(monitorGraphJS)
	})
	mux.HandleFunc("/monitor-family.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(monitorFamilyJS)
	})
	mux.HandleFunc("/monitor-family.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(monitorFamilyCSS)
	})
	mux.HandleFunc("/monitor.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(monitorJS)
	})
	mux.HandleFunc("/api/runs", catalog.listHTTP)
	mux.HandleFunc("/api/storage", catalog.storageHTTP)
	scoped := func(path string, handler func(http.ResponseWriter, *http.Request, *prifly.Engine)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			catalog.engines.RLock()
			defer catalog.engines.RUnlock()
			engine, err := catalog.open(r.URL.Query().Get("source"))
			if err != nil {
				write(w, nil, err)
				return
			}
			defer engine.Close()
			if err := engine.MonitorAccess(r.Context()); err != nil {
				write(w, nil, err)
				return
			}
			handler(w, r, engine)
		})
	}
	scoped("/api/capacity", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		capacity, held, err := engine.AdmissionCapacity(r.Context())
		if err != nil {
			write(w, nil, err)
			return
		}
		queue, err := engine.AdmissionQueue(r.Context())
		if err != nil {
			write(w, nil, err)
			return
		}
		resources, err := engine.HeldResources(r.Context())
		write(w, map[string]any{"capacity": capacity, "held": held, "waiting": queue, "resources": resources}, err)
	})
	scoped("/api/run", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		cut, ok := monitorHistoryCursor(w, r, "cut", -1)
		if !ok {
			return
		}
		view, err := engine.MonitorViewAt(r.Context(), id, cut)
		result := struct {
			prifly.MonitorRunView
			Approval *monitorMRApprovalView `json:"mr_approval,omitempty"`
		}{MonitorRunView: view}
		if err == nil && cut == -1 && (approvalToken != "" || catalog.gitLab != nil) {
			if mr, err := engine.MonitorMRApprovalFor(r.Context(), view); err == nil && mr != nil &&
				(!mr.CanRequest() || approvalToken != "") {
				result.Approval = &monitorMRApprovalView{MonitorMRApproval: mr, ChatURL: "codex://threads/" + mr.Chat,
					Merged: catalog.gitLab.merged(mr)}
				if mr.CanRequest() {
					result.Approval.Token = approvalToken
				}
			}
		}
		write(w, result, err)
	})
	scoped("/api/history", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		after, ok := monitorHistoryCursor(w, r, "after", 0)
		if !ok {
			return
		}
		through, ok := monitorHistoryCursor(w, r, "through", -1)
		if !ok {
			return
		}
		index, err := engine.Store.RunHistory(r.Context(), r.URL.Query().Get("id"), after, through, 200)
		write(w, index, err)
	})
	scoped("/api/history-events", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		through, ok := monitorHistoryCursor(w, r, "through", -1)
		if !ok {
			return
		}
		if through < 0 {
			http.Error(w, "through required", http.StatusBadRequest)
			return
		}
		events, more, err := engine.Store.RunHistoryEvents(r.Context(), r.URL.Query().Get("id"), through, 50)
		write(w, map[string]any{"events": events, "more": more}, err)
	})
	scoped("/api/events", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		after := int64(0)
		if value := r.URL.Query().Get("after"); value != "" {
			var err error
			after, err = strconv.ParseInt(value, 10, 64)
			if err != nil || after < 0 {
				http.Error(w, "invalid event cursor", 400)
				return
			}
		}
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		cut, ok := monitorHistoryCursor(w, r, "cut", -1)
		if !ok {
			return
		}
		view, err := engine.EventsAt(r.Context(), id, cut, after, 200)
		if err != nil {
			write(w, nil, err)
			return
		}
		events := make([]map[string]any, 0, len(view.Events))
		for _, event := range view.Events {
			events = append(events, map[string]any{
				"seq": event.Seq, "type": event.Type, "actor": event.Actor,
				"run_version": event.RunVersion, "data": json.RawMessage(event.Data),
			})
		}
		write(w, map[string]any{"events": events, "more": view.More}, nil)
	})
	// The timing tree is the structural spine: it already carries every stage,
	// step and attempt with its durations and, importantly, the quality of each
	// duration. A monitor that showed 0 where the answer is "unknown" would be
	// telling a story the journal does not.
	scoped("/api/timing", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		view, err := engine.MonitorView(r.Context(), id)
		if err != nil {
			write(w, nil, err)
			return
		}
		write(w, map[string]any{"timing": view.Timing, "read_version": view.SchemaVersion}, nil)
	})
	// What the programs of a Run said about their progress. It changes while
	// the Run's version does not, so it is its own read.
	scoped("/api/progress", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		view, err := engine.ProgramProgress(r.Context(), id)
		write(w, view, err)
	})
	// The newest output of one program attempt, when its executor opened it.
	scoped("/api/output", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id, attempt := r.URL.Query().Get("id"), r.URL.Query().Get("attempt")
		if id == "" || attempt == "" {
			http.Error(w, "id and attempt required", http.StatusBadRequest)
			return
		}
		view, err := engine.ProgramOutput(r.Context(), id, attempt)
		write(w, view, err)
	})
	// Debugging needs the recorded object itself, not a summary of it. This
	// returns the Run as it is stored, so a node can be expanded to exactly
	// what the authority holds about it.
	scoped("/api/state", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		view, err := engine.MonitorView(r.Context(), id)
		write(w, view, err)
	})
	// Debugging a step means reading what it was actually given and what it
	// actually returned, not a summary of either. The bytes are already sealed
	// and addressed, so this hands back exactly the recorded artifact.
	scoped("/api/attachments", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", 400)
			return
		}
		cut, ok := monitorHistoryCursor(w, r, "cut", -1)
		if !ok {
			return
		}
		index, err := engine.AttachmentsAt(r.Context(), id, cut)
		write(w, index, err)
	})
	serveArtifact := func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		revision, _ := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		ref := prifly.ArtifactRef{ArtifactID: r.URL.Query().Get("artifact_id"), Revision: revision, Digest: r.URL.Query().Get("digest")}
		if ref.ArtifactID == "" || ref.Revision < 1 || ref.Digest == "" {
			http.Error(w, "artifact_id, revision and digest required", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/api/attachment" {
			id := r.URL.Query().Get("id")
			if id == "" {
				http.Error(w, "id required", http.StatusBadRequest)
				return
			}
			cut, ok := monitorHistoryCursor(w, r, "cut", -1)
			if !ok {
				return
			}
			index, err := engine.AttachmentsAt(r.Context(), id, cut)
			if err != nil {
				write(w, nil, err)
				return
			}
			if !slices.ContainsFunc(index.Attach, func(row prifly.Attachment) bool { return row.Ref != nil && *row.Ref == ref }) {
				http.NotFound(w, r)
				return
			}
		}
		artifact, data, err := engine.Artifact(ref)
		if err != nil {
			write(w, nil, err)
			return
		}
		if r.URL.Query().Get("inline") == "1" {
			writeMonitorInlineImage(w, data)
			return
		}
		if r.URL.Query().Get("preview") == "1" {
			switch artifact.MediaType {
			case "image/png", "image/jpeg", "image/webp", "image/gif", "video/mp4", "video/webm":
				w.Header().Set("Content-Type", artifact.MediaType)
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
			default:
				http.Error(w, "no inline preview", http.StatusUnsupportedMediaType)
			}
			return
		}
		if r.URL.Query().Get("download") == "1" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", "attachment")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(data)
			return
		}
		// A monitor page is not the place to move a large blob through; the
		// truncation is reported rather than silently applied.
		body, truncated := string(data), false
		if len(data) > monitorArtifactLimit && r.URL.Query().Get("full") != "1" {
			body, truncated = string(data[:monitorArtifactLimit]), true
		}
		write(w, map[string]any{"artifact": artifact, "bytes": len(data), "truncated": truncated, "content": body}, nil)
	}
	scoped("/api/artifact", serveArtifact)
	scoped("/api/attachment", serveArtifact)
	registerMonitorEpics(mux, catalog, scoped, write)
	scoped("/api/tasks", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "id required", http.StatusBadRequest)
			return
		}
		tasks, err := engine.SessionTasks(r.Context(), id)
		if err != nil {
			// A failed read must remain visible, even when no handoff is expected.
			write(w, nil, err)
			return
		}
		write(w, map[string]any{"tasks": tasks}, nil)
	})
	scoped("/api/definitions", func(w http.ResponseWriter, r *http.Request, engine *prifly.Engine) {
		defs, _, err := engine.Inventory()
		if err != nil {
			write(w, nil, err)
			return
		}
		listing := make([]map[string]any, 0, len(defs))
		for _, d := range defs {
			listing = append(listing, map[string]any{"id": d.Ref.ID, "version": d.Ref.Version, "digest": d.Ref.Digest, "kind": d.Kind})
		}
		write(w, map[string]any{"definitions": listing}, nil)
	})

	return mux
}

// monitorArtifactLimit bounds the preview; full text is available on explicit request.
const monitorArtifactLimit = 1 << 20

// The monitor serves a local page over loopback, and a browser will send this
// server whatever Host a page asks it to. Answering only for the address this
// process is listening on keeps another page on the machine, or a name that
// resolves to loopback, from reading an authority through the browser.
func monitorHost(listen string) func(http.Handler) http.Handler {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listen))
	allowed := map[string]bool{}
	if err == nil {
		allowed[net.JoinHostPort(host, port)] = true
		for _, name := range []string{"127.0.0.1", "[::1]", "localhost"} {
			allowed[name+":"+port] = true
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowed[r.Host] {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusMisdirectedRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "this monitor answers only for the address it listens on"})
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !(r.Method == http.MethodPost && (r.URL.Path == "/api/maintenance" || r.URL.Path == "/api/decision-answer" || r.URL.Path == personalPath || r.URL.Path == monitorMRApprovalPath || r.URL.Path == monitorRunNamePath)) {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "read-only monitor", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			documentPolicy := "frame-ancestors 'none'"
			switch r.URL.Path {
			case "/":
				documentPolicy = "frame-ancestors 'self'; frame-src 'self'; font-src 'self'"
			case "/epics":
				documentPolicy += "; frame-src 'self'"
			}
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; media-src 'self'; manifest-src 'self'; worker-src 'self'; "+documentPolicy+"; base-uri 'none'")
			next.ServeHTTP(w, r)
		})
	}
}

func loopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func monitorHistoryCursor(w http.ResponseWriter, r *http.Request, name string, fallback int64) (int64, bool) {
	query := r.URL.Query()
	if !query.Has(name) {
		return fallback, true
	}
	n, err := strconv.ParseInt(query.Get(name), 10, 64)
	if err != nil || n < 0 {
		http.Error(w, "invalid "+name, http.StatusBadRequest)
		return 0, false
	}
	return n, true
}
