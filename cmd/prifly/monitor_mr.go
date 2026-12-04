package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"time"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

const monitorMRApprovalPath = "/api/mr-approval"

type monitorMRApprovalView struct {
	*prifly.MonitorMRApproval
	Token   string `json:"token,omitempty"`
	ChatURL string `json:"chat_url"`
	Merged  bool   `json:"merged,omitempty"`
}

func registerMonitorMRApproval(mux *http.ServeMux, catalog *monitorCatalog) string {
	if catalog.codexExecutable == "" {
		return ""
	}
	token := rand.Text()
	mux.HandleFunc("POST "+monitorMRApprovalPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Content-Type") != "application/json" ||
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PriFly-MR-Approval")), []byte(token)) != 1 {
			http.Error(w, "same-origin confirmation required", http.StatusForbidden)
			return
		}
		var input struct {
			Source string `json:"source"`
			Run    string `json:"run"`
			Review string `json:"review"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		var extra any
		if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF ||
			input.Source == "" || input.Run == "" || input.Review == "" {
			http.Error(w, "invalid approval", http.StatusBadRequest)
			return
		}

		catalog.engines.RLock()
		defer catalog.engines.RUnlock()
		catalog.mu.RLock()
		source, ok := catalog.sources[input.Source]
		catalog.mu.RUnlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		fail := func(err error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			problem, _ := prifly.ProblemFor(err)
			_ = json.NewEncoder(w).Encode(problem)
		}
		info, err := os.Stat(source.Root)
		if err != nil || monitorPhysical(info) != source.physical {
			fail(refusal("monitor_mr_changed", "source changed; refresh the Run"))
			return
		}
		engine, err := prifly.Open(source.Root, false)
		if err != nil {
			fail(err)
			return
		}
		defer engine.Close()
		if engine.Installation.ID != source.Authority {
			fail(refusal("monitor_mr_changed", "authority identity changed; refresh the Run"))
			return
		}
		mr, err := engine.ReserveMonitorMRApproval(r.Context(), input.Run, input.Review)
		if err != nil {
			fail(err)
			return
		}
		// Once claimed, a browser disconnect must not cancel the delivery or
		// its receipt. A lost process result remains visible for reconciliation.
		delivery, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		defer cancel()
		status := "queued"
		cmd := exec.CommandContext(delivery, catalog.codexExecutable, "queue", "--thread", mr.Chat,
			"--message", monitorMRApprovalMessage(r.Host, input.Source, input.Run, *mr), "--resume")
		if err := cmd.Start(); err != nil {
			status = "retry"
		} else if err := cmd.Wait(); err != nil {
			status = "unknown"
		}
		record, finish := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer finish()
		if err := engine.FinishMonitorMRApproval(record, input.Run, *mr, status); err != nil {
			fail(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
	})
	return token
}

func monitorMRApprovalMessage(host, source, runID string, mr prifly.MonitorMRApproval) string {
	query := url.Values{"source": {source}, "id": {runID}}
	receipt := url.URL{Scheme: "http", Host: host, Path: "/api/run", RawQuery: query.Encode()}
	return fmt.Sprintf(
		"Владелец одобрил слияние в мониторе Pri-Fly. Run %q, GitLab MR %q, исходная ветка %q, целевая ветка %q, одобренный SHA %s.\n"+
			"Подтверди одобрение чтением записи монитора: %s . Сверь только поле mr_approval. "+
			"Его review должен быть %s, status — queued, а url и head должны совпасть с сообщением. "+
			"Если status пока dispatching, прочитай запись повторно через несколько секунд. При несовпадении или отсутствии записи сообщи об этом и остановись.\n"+
			"Проверь, что этот MR открыт в GitLab. Если он уже слит, сообщи это в чате. Сверь текущий SHA и обе ветки с одобрением. Проверь обязательные проверки, правила проекта и защиту ветки. "+
			"Если всё совпадает и правила допускают слияние, переведи Draft MR в готовый и выполни слияние именно этого SHA с проверкой SHA в запросе слияния. "+
			"Если ревизия изменилась, проверки не прошли или прав недостаточно, оставь MR без слияния и сообщи причину в этом чате. "+
			"После слияния проверь состояние MR в GitLab и сообщи результат в этом чате.",
		runID, mr.URL, mr.SourceBranch, mr.TargetBranch, mr.Head, receipt.String(), mr.Review,
	)
}
