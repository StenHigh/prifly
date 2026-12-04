package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

const personalPath = "/api/personal"

var viewDefaults = map[string]bool{"artifacts": true, "progress": true, "results": true, "workflow": false, "timeline": false, "executors": false, "journal": false, "history": false, "resources": false, "raw": false, "sources": false, "storage": false}

type pushPolicy struct {
	Enabled     bool              `json:"enabled"`
	Detailed    bool              `json:"detailed"`
	Modes       map[string]string `json:"modes"`
	Success     string            `json:"success"`
	WaitMinutes int               `json:"waitMinutes"`
	Projects    []string          `json:"projects"`
}

func defaultPushPolicy() pushPolicy {
	return pushPolicy{Modes: map[string]string{"question": "normal", "inspection": "normal", "failed": "normal", "partial": "silent", "rejected": "silent", "wait": "off"}, Success: "marked", WaitMinutes: 20, Projects: []string{}}
}
func (p pushPolicy) includes(source string) bool {
	return len(p.Projects) == 0 || slices.Contains(p.Projects, source)
}
func (p pushPolicy) addsProjects(next pushPolicy) bool {
	return len(p.Projects) > 0 && (len(next.Projects) == 0 || slices.ContainsFunc(next.Projects, func(source string) bool { return !p.includes(source) }))
}
func (p pushPolicy) valid() bool {
	defaults := defaultPushPolicy()
	if len(p.Modes) != len(defaults.Modes) || p.WaitMinutes < 1 || p.WaitMinutes > 1440 || !slices.Contains([]string{"never", "marked", "all"}, p.Success) || len(p.Projects) > 256 {
		return false
	}
	for k := range defaults.Modes {
		if !slices.Contains([]string{"off", "silent", "normal"}, p.Modes[k]) {
			return false
		}
	}
	for _, v := range p.Projects {
		if !personalSourceID(v) {
			return false
		}
	}
	return true
}
func personalSourceID(v string) bool { b, e := hex.DecodeString(v); return e == nil && len(b) == 32 }

type personalDevice struct {
	Policy         pushPolicy                `json:"policy"`
	Subscription   *webpush.Subscription     `json:"subscription,omitempty"`
	Since          time.Time                 `json:"since"`
	PolicyRevision uint64                    `json:"policyRevision,omitempty"`
	AllSince       time.Time                 `json:"allSince,omitempty"`
	ProjectSince   map[string]time.Time      `json:"projectSince,omitempty"`
	Watched        map[string]bool           `json:"watched"`
	Cursors        map[string]int64          `json:"cursors"`
	Pending        map[string]personalNotice `json:"pending"`
	Waits          map[string]string         `json:"waits"`
}

func newPersonalDevice() *personalDevice {
	return &personalDevice{Policy: defaultPushPolicy(), Watched: map[string]bool{}, Cursors: map[string]int64{}, Pending: map[string]personalNotice{}, Waits: map[string]string{}}
}
func (d *personalDevice) baseline(now time.Time) {
	d.Since = now.UTC()
	d.AllSince = d.Since
	d.ProjectSince = nil
	d.Cursors = map[string]int64{}
	d.Pending = map[string]personalNotice{}
	d.Waits = map[string]string{}
}

type personalPosition struct {
	source, key string
	events      int64
}

// Capture committed heads before locking preferences. The display catalog can
// still be one refresh behind. Later discoveries use the activation time.
func (m *personalMonitor) positions(ctx context.Context) []personalPosition {
	m.catalog.engines.RLock()
	defer m.catalog.engines.RUnlock()
	var positions []personalPosition
	for _, source := range m.catalog.sourceList() {
		if source.Conflict || ctx.Err() != nil {
			continue
		}
		engine, err := m.catalog.open(source.ID)
		if err != nil {
			continue
		}
		if source.Authority == "" || source.Authority == engine.Installation.ID {
			cursor := ""
			for {
				revisions, next, err := engine.MonitorRevisions(ctx, cursor)
				if err != nil {
					break
				}
				for _, rev := range revisions {
					key := personalRunKey(engine.Installation.ID, source.ID, rev.RunID)
					positions = append(positions, personalPosition{source.ID, key, rev.EventSeq})
				}
				if next == "" {
					break
				}
				cursor = next
			}
		}
		engine.Close()
	}
	return positions
}
func (d *personalDevice) capturePositions(positions []personalPosition, previous *pushPolicy) {
	for _, pos := range positions {
		if d.Policy.includes(pos.source) && (previous == nil || !previous.includes(pos.source)) {
			d.Cursors[pos.key] = pos.events
		}
	}
}
func (d *personalDevice) sourceSince(source string) time.Time {
	if selected, ok := d.ProjectSince[source]; ok {
		return selected
	}
	if !d.AllSince.IsZero() {
		return d.AllSince
	}
	return d.Since
}

// Keep the original baseline for projects that stay selected. A restored or
// newly discovered project starts at its own selection time even if offline.
func (d *personalDevice) changeProjects(previous pushPolicy, now time.Time) {
	next := d.Policy
	selection := make(map[string]time.Time)
	if len(next.Projects) == 0 {
		for _, source := range previous.Projects {
			selection[source] = d.sourceSince(source)
		}
		d.AllSince = now
	} else {
		for _, source := range next.Projects {
			if previous.includes(source) {
				selection[source] = d.sourceSince(source)
			} else {
				selection[source] = now
			}
		}
	}
	d.ProjectSince = selection
	retained := func(key string) bool {
		_, rest, _ := strings.Cut(key, "/")
		source, _, ok := strings.Cut(rest, "/")
		return ok && previous.includes(source) && next.includes(source)
	}
	for key := range d.Cursors {
		if !retained(key) {
			delete(d.Cursors, key)
		}
	}
	for key := range d.Waits {
		if !retained(key) {
			delete(d.Waits, key)
		}
	}
}
func (d *personalDevice) setPolicy(next pushPolicy, now time.Time, positions []personalPosition) {
	old := d.Policy
	d.Policy = next
	d.PolicyRevision++
	if old.Enabled != next.Enabled {
		d.baseline(now)
		if next.Enabled {
			d.capturePositions(positions, nil)
		}
	} else if next.Enabled && !slices.Equal(old.Projects, next.Projects) {
		d.changeProjects(old, now.UTC())
		d.capturePositions(positions, &old)
	}
	for key, n := range d.Pending {
		waitChanged := n.Kind == "wait" && old.WaitMinutes != next.WaitMinutes
		if d.mode(n) == "off" || waitChanged {
			delete(d.Pending, key)
			if n.Kind == "wait" {
				delete(d.Waits, n.Authority+"/"+n.Source+"/"+n.Run+"/"+n.Attempt)
			}
		}
	}
}

type personalState struct {
	Version int                        `json:"version"`
	Views   map[string]bool            `json:"views"`
	Devices map[string]*personalDevice `json:"devices"`
	Private string                     `json:"private"`
	Public  string                     `json:"public"`
}
type personalMonitor struct {
	dir, origin, token string
	catalog            *monitorCatalog
	client             *http.Client
}

func personalHash(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}
func openPersonalMonitor(c *monitorCatalog, address, public string) (*personalMonitor, error) {
	if public != "" {
		u, err := url.Parse(public)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Scheme+"://"+u.Host != public {
			return nil, errors.New("PRIFLY_MONITOR_PUBLIC_ORIGIN requires an HTTPS origin")
		}
	}
	scope := public
	if scope == "" {
		scope = "http://" + address
	}
	m := &personalMonitor{dir: filepath.Join(c.registry, "personal", personalHash(scope)), origin: public, token: rand.Text(), catalog: c, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return nil, err
	}
	err := m.state(func(s *personalState) (bool, error) { return false, nil })
	return m, err
}

// A second Full for this origin shares the same settings and delivery journal.
// The lock lives beside the state file so atomic replacement preserves exclusion.
func (m *personalMonitor) state(fn func(*personalState) (bool, error)) error {
	lock, err := os.OpenFile(filepath.Join(m.dir, "state.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	path := filepath.Join(m.dir, "settings.json")
	data, err := os.ReadFile(path)
	fresh := errors.Is(err, os.ErrNotExist)
	var s personalState
	if fresh {
		private, public, keyErr := webpush.GenerateVAPIDKeys()
		if keyErr != nil {
			return keyErr
		}
		s = personalState{Version: 1, Private: private, Public: public, Views: map[string]bool{}, Devices: map[string]*personalDevice{}}
	} else if err != nil {
		return err
	} else if err = json.Unmarshal(data, &s); err != nil {
		return err
	}
	if s.Version != 1 || s.Private == "" || s.Public == "" || s.Devices == nil || s.Views == nil {
		return errors.New("invalid personal monitor store")
	}
	changed, err := fn(&s)
	if err != nil || (!changed && !fresh) {
		return err
	}
	f, err := os.CreateTemp(m.dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(s); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(m.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func validPushSubscription(s *webpush.Subscription) bool {
	if s == nil || len(s.Endpoint) > 3072 {
		return false
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Host != u.Hostname() || len(u.Path) < 2 {
		return false
	}
	// Only the browser vendors' delivery services may receive outbound requests.
	host := u.Hostname()
	if host != "fcm.googleapis.com" && host != "updates.push.services.mozilla.com" && host != "web.push.apple.com" && !strings.HasSuffix(host, ".push.apple.com") {
		return false
	}
	key, err := base64.RawURLEncoding.DecodeString(s.Keys.P256dh)
	if err != nil {
		return false
	}
	if _, err = ecdh.P256().NewPublicKey(key); err != nil {
		return false
	}
	auth, err := base64.RawURLEncoding.DecodeString(s.Keys.Auth)
	return err == nil && len(auth) == 16
}

type personalRequest struct {
	Action       string                `json:"action"`
	Block        string                `json:"block"`
	Value        bool                  `json:"value"`
	Policy       *pushPolicy           `json:"policy"`
	Subscription *webpush.Subscription `json:"subscription"`
	Source       string                `json:"source"`
	Run          string                `json:"run"`
}

var errPersonalInput = errors.New("invalid personal settings")

func (m *personalMonitor) serve(w http.ResponseWriter, r *http.Request) {
	deviceKey := r.Header.Get("X-PriFly-Device")
	deviceBytes, err := base64.RawURLEncoding.DecodeString(deviceKey)
	if err != nil || len(deviceBytes) != 32 {
		http.Error(w, "device credential required", http.StatusBadRequest)
		return
	}
	id := personalHash(deviceKey)
	var req personalRequest
	if r.Method == http.MethodPost {
		origin := r.Header.Get("Origin")
		if (origin != "http://"+r.Host && (m.origin == "" || origin != m.origin)) || r.Header.Get("Content-Type") != "application/json" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-PriFly-Settings")), []byte(m.token)) != 1 {
			http.Error(w, "same-origin settings submission required", http.StatusForbidden)
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Action == "" {
			http.Error(w, "invalid settings", http.StatusBadRequest)
			return
		}
	} else if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "unsupported method", http.StatusMethodNotAllowed)
		return
	}
	started := time.Now()
	var positions []personalPosition
	var reply map[string]any
	needPositions := errors.New("read current Run positions")
	positionsReady := false
	apply := func(s *personalState) (bool, error) {
		d := s.Devices[id]
		if d == nil {
			d = newPersonalDevice()
		}
		switch req.Action {
		case "":
		case "view":
			if _, ok := viewDefaults[req.Block]; !ok {
				return false, errPersonalInput
			}
			s.Views[req.Block] = req.Value
		case "revoke":
			delete(s.Devices, id)
			d = newPersonalDevice()
		case "device", "subscribe", "watch":
			if s.Devices[id] == nil && len(s.Devices) >= 128 {
				return false, errPersonalInput
			}
			switch req.Action {
			case "device":
				if req.Policy == nil || !req.Policy.valid() || (req.Policy.Enabled && d.Subscription == nil) {
					return false, errPersonalInput
				}
				if req.Policy.Enabled && (!d.Policy.Enabled || d.Policy.addsProjects(*req.Policy)) && !positionsReady {
					return false, needPositions
				}
				d.setPolicy(*req.Policy, started, positions)
			case "subscribe":
				if !validPushSubscription(req.Subscription) {
					return false, errPersonalInput
				}
				for otherID, other := range s.Devices {
					if otherID != id && other.Subscription != nil && other.Subscription.Endpoint == req.Subscription.Endpoint {
						return false, errPersonalInput
					}
				}
				if !d.Policy.Enabled || d.Subscription == nil || d.Subscription.Endpoint != req.Subscription.Endpoint {
					if !positionsReady {
						return false, needPositions
					}
					d.baseline(started)
					d.capturePositions(positions, nil)
				}
				d.Subscription = req.Subscription
				d.Policy.Enabled = true
			case "watch":
				if !personalSourceID(req.Source) || !strings.HasPrefix(req.Run, "run:") || len(req.Run) > 150 {
					return false, errPersonalInput
				}
				key := req.Source + "/" + req.Run
				if req.Value {
					if len(d.Watched) >= 2048 && !d.Watched[key] {
						return false, errPersonalInput
					}
					d.Watched[key] = true
				} else {
					delete(d.Watched, key)
				}
			}
			s.Devices[id] = d
		default:
			return false, errPersonalInput
		}
		views := map[string]bool{}
		for k, v := range viewDefaults {
			views[k] = v
		}
		for k, v := range s.Views {
			views[k] = v
		}
		reply = map[string]any{"views": views, "policy": d.Policy, "watched": d.Watched, "subscribed": d.Subscription != nil, "publicKey": s.Public, "token": m.token}
		return req.Action != "", nil
	}
	err = m.state(apply)
	if errors.Is(err, needPositions) {
		positions = m.positions(r.Context())
		positionsReady = true
		err = m.state(apply)
	}
	if errors.Is(err, errPersonalInput) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "personal settings unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}
