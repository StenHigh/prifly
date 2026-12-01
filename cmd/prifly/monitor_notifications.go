package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	prifly "github.com/stenhigh/prifly/internal/runtime"
)

type personalNotice struct {
	Kind, Source, Authority, Run, Detail, Attempt, Activation, Check, Decision, Digest, RequestDigest, Delivery string
	Record                                                                                                      int
	Seq, Cut                                                                                                    int64
	At, QueuedAt, Next                                                                                          time.Time
	Tries                                                                                                       int
}

func (n personalNotice) key() string {
	parts := []string{n.Authority, n.Source, n.Run, n.Kind, strconv.FormatInt(n.Seq, 10), n.Delivery}
	if n.Kind == "inspection" && (n.Attempt != "" || n.Check != "") {
		parts = append(parts, n.Attempt, n.Check)
	}
	return personalHash(strings.Join(parts, "/"))[:32]
}
func (n personalNotice) route() string {
	p := url.Values{"source": {n.Source}, "run": {n.Run}, "focus": {"1"}}
	switch n.Kind {
	case "question":
		p.Set("tab", "facts")
		p.Set("decision", n.Decision)
		if n.Activation != "" {
			p.Set("decision_activation", n.Activation)
		} else {
			p.Set("decision_attempt", n.Attempt)
		}
		p.Set("decision_digest", n.Digest)
		if n.Record > 0 {
			p.Set("decision_record", strconv.Itoa(n.Record))
		}
	case "wait":
		p.Set("tab", "workflow")
		p.Set("node", n.Attempt)
	case "failed", "inspection":
		p.Set("tab", "journal")
		p.Set("event", strconv.FormatInt(n.Seq, 10))
	case "rejected":
		p.Set("tab", "facts")
	default:
		p.Set("tab", "overview")
	}
	if n.Cut > 0 && n.Kind != "question" && n.Kind != "wait" && n.Kind != "inspection" {
		p.Set("cut", strconv.FormatInt(n.Cut, 10))
	}
	return "/#" + p.Encode()
}
func (d *personalDevice) mode(n personalNotice) string {
	if !d.Policy.Enabled || d.Subscription == nil || !d.Policy.includes(n.Source) {
		return "off"
	}
	if n.Kind == "succeeded" {
		if d.Policy.Success == "all" || (d.Policy.Success == "marked" && d.Watched[n.Source+"/"+n.Run]) {
			return "silent"
		}
		return "off"
	}
	return d.Policy.Modes[n.Kind]
}

var noticeTitles = map[string]string{"question": "Нужен ваш ответ", "inspection": "Требуется ручная проверка", "failed": "Выполнение задачи прервано", "partial": "Задача выполнена частично", "rejected": "Результат отклонён", "succeeded": "Задача выполнена", "wait": "Шаг ожидает исполнителя"}

func (n personalNotice) payload(d *personalDevice) []byte {
	body := "Открыть Run в Pri-Fly"
	if d.Policy.Detailed && n.Detail != "" {
		body = string([]rune(n.Detail)[:min(len([]rune(n.Detail)), 180)])
	}
	v, _ := json.Marshal(map[string]any{"title": noticeTitles[n.Kind], "body": body, "path": n.route(), "tag": n.key(), "silent": d.mode(n) == "silent"})
	return v
}
func pushTime(utc string) time.Time { t, _ := time.Parse(time.RFC3339Nano, utc); return t }
func waitDelivery(a *prifly.Attempt) string {
	return a.ID + "/" + strconv.FormatInt(a.Session.DeliveryGeneration, 10) + "/" + a.Session.Handed.UTC
}

// The ledger appends each question and updates its answer in place. A request
// digest distinguishes two deliveries of the same definition to one Attempt.
func (n personalNotice) questionRecord(v prifly.MonitorRunView) int {
	q := v.Run.PendingDecision
	if q == nil || v.AnswerQueued || q.DecisionID != n.Decision || q.AttemptID != n.Attempt || q.DefinitionDigest != n.Digest || (n.RequestDigest != "" && n.RequestDigest != v.PendingRequestDigest) {
		return 0
	}
	if q.OwnerTarget != nil {
		t := q.OwnerTarget
		if n.Activation != t.ActivationID || n.RequestDigest == "" || t.RecordNumber < 1 || t.RecordNumber > len(v.Run.DecisionLedger) || (n.Record != 0 && n.Record != t.RecordNumber) {
			return 0
		}
		record := v.Run.DecisionLedger[t.RecordNumber-1]
		if record.Status != "pending" || record.OwnerTarget == nil || *record.OwnerTarget != *t || record.RequestDigest != n.RequestDigest {
			return 0
		}
		return t.RecordNumber
	}
	if n.Activation != "" {
		return 0
	}
	index, matches := 0, 0
	for i, rec := range v.Run.DecisionLedger {
		if rec.DefinitionID != n.Decision || rec.AttemptID != n.Attempt || rec.DefinitionDigest != n.Digest {
			continue
		}
		matches++
		if rec.Status == "pending" {
			if index != 0 {
				return 0
			}
			index = i + 1
		}
	}
	if (n.RequestDigest == "" && matches != 1) || (n.Record != 0 && n.Record != index) {
		return 0
	}
	return index
}
func (n personalNotice) current(v prifly.MonitorRunView) bool {
	r := v.Run
	switch n.Kind {
	case "question":
		return n.questionRecord(v) != 0
	case "inspection":
		if n.Attempt != "" {
			a := r.Attempts[n.Attempt]
			return a != nil && a.Status == "uncertain" && a.Settled == nil
		}
		if n.Check != "" {
			c := r.CheckExecutions[n.Check]
			return c != nil && c.Status == "uncertain" && c.Settled == nil
		}
		return r.Status == "uncertain"
	case "wait":
		a := r.Attempts[n.Attempt]
		return a != nil && a.Settled == nil && a.Session != nil && a.Session.HostState == prifly.SessionAwaiting && a.Session.Taken == nil && n.Delivery == waitDelivery(a)
	}
	return true
}
func eventNotices(ctx context.Context, engine *prifly.Engine, row monitorRun, authority string, v prifly.MonitorRunView, after int64, since time.Time) ([]personalNotice, error) {
	var out []personalNotice
	for _, kind := range []string{"decision.requested", "state.changed"} {
		cursor := after
		for cursor < v.EventSequence {
			events, more, err := engine.Store.ReadEventsOfType(ctx, row.ID, kind, cursor, v.EventSequence, 100)
			if err != nil {
				return nil, err
			}
			for _, e := range events {
				cursor = e.Seq
				var p struct {
					Observation   prifly.Observation     `json:"observation"`
					RequestDigest string                 `json:"request_digest"`
					Request       prifly.DecisionRequest `json:"request"`
					Transitions   []prifly.StateChange   `json:"transitions"`
				}
				if err = json.Unmarshal(e.Data, &p); err != nil {
					return nil, err
				}
				n := personalNotice{Source: row.Source, Authority: authority, Run: row.ID, Detail: row.Subject, Seq: e.Seq, Cut: e.Cut, At: pushTime(p.Observation.UTC)}
				if !since.IsZero() && !n.At.After(since) {
					continue
				}
				if kind == "decision.requested" {
					n.Kind = "question"
					n.Attempt = p.Request.AttemptID
					if p.Request.OwnerTarget != nil {
						n.Activation = p.Request.OwnerTarget.ActivationID
					}
					n.Decision = p.Request.DecisionID
					n.Digest = p.Request.DefinitionDigest
					n.RequestDigest = p.RequestDigest
					n.Record = n.questionRecord(v)
					if n.Record > 0 {
						out = append(out, n)
					}
					continue
				}
				typedInspection := false
				for _, t := range p.Transitions {
					if t.To != "uncertain" || (t.Kind != "attempt" && t.Kind != "check_execution") {
						continue
					}
					typedInspection = true
					notice := n
					notice.Kind = "inspection"
					if t.Kind == "attempt" {
						notice.Attempt = t.ID
					} else {
						notice.Check = t.ID
					}
					if notice.current(v) {
						out = append(out, notice)
					}
				}
				for _, t := range p.Transitions {
					if t.Kind != "run" || t.ID != row.ID {
						continue
					}
					switch t.To {
					case "failed":
						n.Kind = "failed"
					case "uncertain":
						if !typedInspection {
							n.Kind = "inspection"
						}
					case "completed":
						outcome := v.Run.Outcome
						if v.Run.Status != "completed" || v.Run.Settled == nil || v.Run.Settled.UTC != t.At.UTC {
							historical, err := engine.MonitorViewAt(ctx, row.ID, e.Cut)
							if err != nil {
								return nil, err
							}
							outcome = historical.Run.Outcome
						}
						if outcome != nil && slices.Contains([]string{"succeeded", "partial", "rejected"}, *outcome) {
							n.Kind = *outcome
						}
					}
				}
				if n.Kind != "" && n.current(v) {
					out = append(out, n)
				}
			}
			if !more || len(events) == 0 {
				break
			}
		}
	}
	return out, nil
}
func (m *personalMonitor) withNoticeRun(ctx context.Context, source, authority, id string, fn func(*prifly.Engine, prifly.MonitorRunView) error) error {
	m.catalog.engines.RLock()
	defer m.catalog.engines.RUnlock()
	for _, s := range m.catalog.sourceList() {
		if s.ID == source && s.Authority == authority && s.Indexed && !s.Conflict && s.Error == "" {
			e, err := m.catalog.open(source)
			if err != nil {
				return err
			}
			defer e.Close()
			if e.Installation.ID != authority {
				return errors.New("source identity changed")
			}
			if err = e.MonitorAccess(ctx); err != nil {
				return err
			}
			v, err := e.MonitorView(ctx, id)
			if err != nil {
				return err
			}
			return fn(e, v)
		}
	}
	return errors.New("source unavailable")
}
func personalRunKey(authority, source, run string) string {
	return authority + "/" + source + "/" + run
}
func noticeRowKey(row monitorRun, a string) string { return personalRunKey(a, row.Source, row.ID) }
func (m *personalMonitor) scanNoticeRow(ctx context.Context, id string, d *personalDevice, authority string, row monitorRun, now time.Time) {
	key := noticeRowKey(row, authority)
	after, known := d.Cursors[key]
	checkWait := d.Policy.Modes["wait"] != "off" && row.AwaitingHosts > 0
	if row.Events <= after && !checkWait {
		return
	}
	if !d.Policy.includes(row.Source) {
		return
	}
	_ = m.withNoticeRun(ctx, row.Source, authority, row.ID, func(e *prifly.Engine, v prifly.MonitorRunView) error {
		// Once the Run is known, its committed sequence orders events across clock changes.
		cutoff := d.sourceSince(row.Source)
		if known {
			cutoff = time.Time{}
		}
		notices, err := eventNotices(ctx, e, row, authority, v, after, cutoff)
		if err != nil {
			return err
		}
		if checkWait {
			for _, a := range v.Run.Attempts {
				if a == nil || a.Session == nil || a.Settled != nil || a.Session.Taken != nil || a.Session.HostState != prifly.SessionAwaiting {
					continue
				}
				n := personalNotice{Kind: "wait", Source: row.Source, Authority: authority, Run: row.ID, Attempt: a.ID, Detail: row.Subject, Delivery: waitDelivery(a), At: pushTime(a.Session.Handed.UTC).Add(time.Duration(d.Policy.WaitMinutes) * time.Minute)}
				if n.At.After(d.sourceSince(row.Source)) && !n.At.After(now) && d.Waits[key+"/"+a.ID] != n.Delivery {
					notices = append(notices, n)
				}
			}
		}
		return m.state(func(s *personalState) (bool, error) {
			return s.Devices[id].enqueue(d, key, v.EventSequence, notices, now), nil
		})
	})
}
func (current *personalDevice) enqueue(scanned *personalDevice, key string, sequence int64, notices []personalNotice, now time.Time) bool {
	if current == nil || !current.Since.Equal(scanned.Since) || current.PolicyRevision != scanned.PolicyRevision || !current.Policy.Enabled || current.Cursors[key] != scanned.Cursors[key] {
		return false
	}
	changed := current.Cursors[key] != sequence
	current.Cursors[key] = sequence
	for _, n := range notices {
		if current.mode(n) == "off" {
			continue
		}
		if n.Kind == "wait" {
			current.Waits[key+"/"+n.Attempt] = n.Delivery
		}
		n.QueuedAt = now
		current.Pending[n.key()] = n
		changed = true
	}
	return changed
}
func (d *personalDevice) hasDelivery(previous *personalDevice, key string, n personalNotice) bool {
	return d != nil && d.Since.Equal(previous.Since) && d.Pending[key] == n
}
func (m *personalMonitor) deliverNotice(ctx context.Context, id, key string, now time.Time) {
	var n personalNotice
	var d *personalDevice
	var public, private string
	_ = m.state(func(s *personalState) (bool, error) {
		d = s.Devices[id]
		if d == nil {
			return false, nil
		}
		n = d.Pending[key]
		public = s.Public
		private = s.Private
		return false, nil
	})
	if d == nil || n.Kind == "" || n.Next.After(now) {
		return
	}
	queuedAt := n.QueuedAt
	if queuedAt.IsZero() {
		queuedAt = n.At
	}
	discard := d.mode(n) == "off" || now.Sub(queuedAt) > 24*time.Hour
	code := 0
	if !discard {
		err := m.withNoticeRun(ctx, n.Source, n.Authority, n.Run, func(_ *prifly.Engine, v prifly.MonitorRunView) error { discard = !n.current(v); return nil })
		if err != nil {
			return
		}
	}
	if !discard {
		// The source read can overlap a change of subscription, threshold or privacy mode.
		var live *personalDevice
		err := m.state(func(s *personalState) (bool, error) {
			if current := s.Devices[id]; current.hasDelivery(d, key, n) {
				live = current
			}
			return false, nil
		})
		if err != nil || live == nil {
			return
		}
		d = live
		discard = d.mode(n) == "off"
	}
	if !discard {
		urgency := webpush.UrgencyHigh
		if d.mode(n) == "silent" {
			urgency = webpush.UrgencyLow
		}
		subscriber := m.origin
		if subscriber == "" {
			subscriber = "operator@localhost"
		}
		resp, err := webpush.SendNotificationWithContext(ctx, n.payload(d), d.Subscription, &webpush.Options{HTTPClient: m.client, VAPIDPublicKey: public, VAPIDPrivateKey: private, Subscriber: subscriber, Urgency: urgency, Topic: key, TTL: 3600})
		if err == nil && resp != nil {
			code = resp.StatusCode
			resp.Body.Close()
		}
	}
	_ = m.state(func(s *personalState) (bool, error) {
		curr := s.Devices[id]
		if !curr.hasDelivery(d, key, n) {
			return false, nil
		}
		if code == http.StatusGone || code == http.StatusNotFound {
			curr.Subscription = nil
			curr.Policy.Enabled = false
			curr.baseline(now)
			return true, nil
		}
		if discard || (code >= 200 && code < 300) || n.Tries >= 7 {
			delete(curr.Pending, key)
			return true, nil
		}
		n.Tries++
		n.Next = now.Add(time.Minute * time.Duration(1<<min(n.Tries-1, 6)))
		curr.Pending[key] = n
		return true, nil
	})
}
func (m *personalMonitor) tick(ctx context.Context, now time.Time) {
	lock, err := os.OpenFile(filepath.Join(m.dir, "delivery.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	var devices map[string]*personalDevice
	if m.state(func(s *personalState) (bool, error) { devices = s.Devices; return false, nil }) != nil || len(devices) == 0 {
		return
	}
	sources := m.catalog.sourceList()
	for id, d := range devices {
		if !d.Policy.Enabled || d.Subscription == nil {
			continue
		}
		for _, src := range sources {
			if !src.Indexed || src.Conflict || src.Error != "" {
				continue
			}
			m.catalog.mu.RLock()
			var rows []monitorRun
			for _, r := range m.catalog.runs[src.ID] {
				rows = append(rows, r)
			}
			m.catalog.mu.RUnlock()
			for _, r := range rows {
				if ctx.Err() != nil {
					return
				}
				m.scanNoticeRow(ctx, id, d, src.Authority, r, now)
			}
		}
		var keys []string
		_ = m.state(func(s *personalState) (bool, error) {
			if curr := s.Devices[id]; curr != nil {
				for k := range curr.Pending {
					keys = append(keys, k)
				}
			}
			return false, nil
		})
		for _, k := range keys {
			if ctx.Err() != nil {
				return
			}
			m.deliverNotice(ctx, id, k, now)
		}
	}
}
func (m *personalMonitor) run(ctx context.Context) {
	timer := time.NewTicker(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-timer.C:
			m.tick(ctx, now)
		}
	}
}
