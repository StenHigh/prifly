package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stenhigh/prifly/internal/local"
)

const attachmentVersion = "artifact-attachments/1"
const maxAttachmentLinks = 512
const attachmentByteBudget = 128 << 20

type Attachment struct {
	RecordedEventSeq      int64        `json:"recorded_event_seq,omitempty"`
	VisibleFromRunVersion int64        `json:"visible_from_run_version,omitempty"`
	Publication           bool         `json:"publication,omitempty"`
	Parent                ArtifactRef  `json:"parent"`
	Attempt               string       `json:"attempt_id,omitempty"`
	Output                string       `json:"output_port,omitempty"`
	Origin                string       `json:"origin"`
	Field                 string       `json:"field,omitempty"`
	Name                  string       `json:"name"`
	Target                string       `json:"target,omitempty"`
	Ref                   *ArtifactRef `json:"ref,omitempty"`
	Media                 string       `json:"media_type,omitempty"`
	Size                  int64        `json:"size_bytes,omitempty"`
	Reason                string       `json:"reason,omitempty"`
}

type RunAttachments struct {
	TruncatedEventSeq int64        `json:"truncated_event_seq,omitempty"`
	SchemaVersion     string       `json:"schema_version"`
	RunID             string       `json:"run_id"`
	Attach            []Attachment `json:"attach"`
	Truncated         bool         `json:"truncated,omitempty"`
}

func (v RunAttachments) MarshalJSON() ([]byte, error) {
	if v.SchemaVersion == "" {
		return json.Marshal(struct {
			RunID string `json:"run_id"`
		}{v.RunID})
	}
	type plain RunAttachments
	return json.Marshal(plain(v))
}

func (e *Engine) readAttachments(ctx context.Context, r Run) (RunAttachments, error) {
	var v RunAttachments
	snapshot, err := e.Store.ReadAuthority(ctx, epicAuthorityKey("attachments", r.ID))
	if errors.Is(err, local.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(snapshot.Data, &v); err != nil || v.RunID != r.ID || v.SchemaVersion != attachmentVersion {
		return v, local.ErrIntegrity
	}
	v.Attach = slices.DeleteFunc(v.Attach, r.retiredAttachment)
	return v, nil
}

type attachmentBudget struct {
	sizes map[ArtifactRef]int64
	bytes int64
	rows  []Attachment
}

func newAttachmentBudget(rows []Attachment) *attachmentBudget {
	b := &attachmentBudget{sizes: map[ArtifactRef]int64{}, rows: slices.Clone(rows)}
	for _, row := range rows {
		if row.Ref != nil {
			if _, ok := b.sizes[*row.Ref]; !ok {
				b.sizes[*row.Ref] = row.Size
				b.bytes += row.Size
			}
		}
	}
	return b
}

// reserve counts a shared revision once, even when several parents mention it.
func (b *attachmentBudget) reserve(row Attachment) bool {
	if slices.ContainsFunc(b.rows, func(old Attachment) bool {
		return old.Parent == row.Parent && old.Attempt == row.Attempt && old.Output == row.Output && old.Origin == row.Origin && old.Field == row.Field && old.Target == row.Target && old.Name == row.Name && (old.Ref == nil && row.Ref == nil || old.Ref != nil && row.Ref != nil && *old.Ref == *row.Ref)
	}) {
		return true
	}
	var extra int64
	if row.Ref != nil {
		if _, ok := b.sizes[*row.Ref]; !ok {
			extra = row.Size
		}
	}
	if len(b.rows) >= maxAttachmentLinks || b.bytes+extra > attachmentByteBudget {
		return false
	}
	b.rows = append(b.rows, row)
	b.bytes += extra
	if row.Ref != nil {
		b.sizes[*row.Ref] = row.Size
	}
	return true
}

func attachmentWrite(r Run, rows []Attachment, truncated, explicit bool) local.AuthorityMutation {
	id := r.ID
	return local.AuthorityMutation{Key: epicAuthorityKey("attachments", id), Transform: func(snapshot local.AuthoritySnapshot) (json.RawMessage, error) {
		v := RunAttachments{SchemaVersion: attachmentVersion, RunID: id, Attach: []Attachment{}}
		if len(snapshot.Data) > 0 {
			if err := json.Unmarshal(snapshot.Data, &v); err != nil || v.SchemaVersion != attachmentVersion || v.RunID != id {
				return nil, local.ErrIntegrity
			}
		}
		v.Truncated = v.Truncated || truncated
		v.Attach = slices.DeleteFunc(v.Attach, r.retiredAttachment)
		b := newAttachmentBudget(v.Attach)
		for _, row := range rows {
			row.VisibleFromRunVersion = snapshot.NextRunVersion
			row.RecordedEventSeq = snapshot.NextEventSeq
			if !b.reserve(row) {
				if explicit {
					return nil, local.Reject("attachment_budget_exhausted", "Run attachment limit reached")
				}
				v.Truncated = true
			}
		}
		if v.Truncated && v.TruncatedEventSeq == 0 {
			v.TruncatedEventSeq = snapshot.NextEventSeq
		}
		v.Attach = b.rows
		return json.Marshal(v)
	}}
}

// A settled attempt cannot publish another port or artifact. Keep its pending
// check subjects until the exact acceptance or publication decision arrives.
func (r Run) retiredAttachment(row Attachment) bool {
	if row.Output == "" && !row.Publication {
		return false
	}
	a := r.Attempts[row.Attempt]
	if a == nil || a.Settled == nil {
		return false
	}
	if _, visible := visibleAttachment(r, row); visible {
		return false
	}
	if row.Publication {
		p := r.PendingArtifactPublication
		return p == nil || p.AttemptID != a.ID || p.Artifact != row.Parent
	}
	if p := r.PendingAcceptance; p != nil && p.ProducerAttemptID == a.ID && p.Status != "failed" {
		ref, pending := p.Bindings[row.Output]
		if pending && (row.Parent.Digest == "" || row.Parent == ref) {
			return false
		}
	}
	return true
}

// A prepared output port only acquires a public parent when its result is accepted.
func visibleAttachment(r Run, row Attachment) (Attachment, bool) {
	if row.Publication {
		return row, slices.ContainsFunc(r.ArtifactPublications, func(pub ArtifactPublication) bool { return pub.AttemptID == row.Attempt && pub.Artifact == row.Parent })
	}
	if row.Output != "" {
		a := r.Attempts[row.Attempt]
		if a == nil || a.Accepted == nil {
			return row, false
		}
		ref, ok := a.Accepted.Outputs[row.Output]
		if !ok || row.Parent.Digest != "" && ref != row.Parent {
			return row, false
		}
		row.Parent = ref
	}
	return row, true
}

func (e *Engine) Attachments(ctx context.Context, id string) (RunAttachments, error) {
	return e.AttachmentsAt(ctx, id, -1)
}

func (e *Engine) AttachmentsAt(ctx context.Context, id string, cut int64) (RunAttachments, error) {
	if _, err := e.readAccess(ctx); err != nil {
		return RunAttachments{}, err
	}
	read, err := e.Store.ReadAt(ctx, id, cut, 0, 1)
	if err != nil {
		return RunAttachments{}, err
	}
	r, err := e.decodeSnapshot(read.Snapshot)
	if err != nil {
		return RunAttachments{}, err
	}
	v, err := e.readAttachments(ctx, r)
	if err != nil {
		return v, err
	}
	if v.SchemaVersion == "" {
		v.RunID = id
		return v, nil
	}
	if cut >= 0 && v.TruncatedEventSeq > read.Snapshot.EventSeq {
		v.Truncated = false
		v.TruncatedEventSeq = 0
	}
	rows := make([]Attachment, 0, len(v.Attach))
	for _, row := range v.Attach {
		if cut >= 0 && (row.RecordedEventSeq == 0 || row.RecordedEventSeq > read.Snapshot.EventSeq) {
			continue
		}
		if row, ok := visibleAttachment(r, row); ok {
			rows = append(rows, row)
		}
	}
	v.Attach = rows
	return v, nil
}

func attachmentURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func attachmentPath(s string) bool {
	if !safeRelative(s) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(s), "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func (e *Engine) sealAttachment(run string, row Attachment, data []byte, media string, budget *attachmentBudget) (Attachment, error) {
	id := derivedID("artifact", run, "attachment", media, rawDigest(data))
	ref := ArtifactRef{ArtifactID: id, Revision: 1, Digest: rawDigest(data)}
	row.Ref, row.Media, row.Size = &ref, media, int64(len(data))
	if !budget.reserve(row) {
		row.Ref = nil
		row.Reason = "attachment_budget_exhausted"
		return row, nil
	}
	producer := map[string]any{"kind": "authority", "authority_id": e.Installation.ID, "command_id": derivedID("command", id), "port": "attach"}
	a, err := e.putArtifact(data, "blob", nil, id, producer, nil, nil, media)
	if err != nil {
		return row, err
	}
	ref = a.Ref()
	row.Ref = &ref
	row.Media = a.MediaType
	row.Size = a.SizeBytes
	return row, nil
}

func (e *Engine) captureLink(run, root, base string, row Attachment, budget *attachmentBudget) (Attachment, error) {
	if attachmentURL(row.Target) {
		data, _ := json.Marshal(map[string]string{"url": row.Target})
		return e.sealAttachment(run, row, data, "application/vnd.prifly.url+json", budget)
	}
	path := row.Target
	if row.Origin == "text" {
		path, _, _ = strings.Cut(path, "#")
	}
	if strings.HasSuffix(path, "/") {
		row.Reason = "directory_manifest_missing"
		return row, nil
	}
	decoded := path
	var err error
	if row.Origin == "text" {
		decoded, err = url.PathUnescape(path)
	}
	if err != nil {
		row.Reason = "unsafe_path"
		return row, nil
	}
	path = strings.TrimPrefix(decoded, "./")
	resolved := filepath.Join(base, path)
	if root == "" || path == "" || filepath.IsAbs(path) || strings.Contains(path, "://") || strings.ContainsRune(path, '\\') || !attachmentPath(resolved) || (base != "" && !attachmentPath(base)) {
		row.Reason = "unsafe_path"
		return row, nil
	}
	if e.attachmentAuthorityFile(root, resolved) {
		row.Reason = "unsafe_path"
		return row, nil
	}
	data, err := readLocal(root, resolved, MaxArtifactBytes)
	if err != nil {
		row.Reason = "file_unavailable"
		if errors.Is(err, os.ErrNotExist) {
			row.Reason = "file_missing"
		}
		return row, nil
	}
	media := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if media == "" {
		media = "application/octet-stream"
	}
	return e.sealAttachment(run, row, data, media, budget)
}

// A selected checkout may contain a separately initialized authority. Its
// private store is outside the set of files a document may attach.
func (e *Engine) attachmentAuthorityFile(root, path string) bool {
	if e.Root == "" {
		return false
	}
	authority, err := filepath.Rel(root, e.Root)
	if err != nil || !filepath.IsLocal(authority) {
		return false
	}
	if authority != "." {
		return path == authority || strings.HasPrefix(path, authority+string(filepath.Separator))
	}
	cfg := e.Config.Configuration
	for _, private := range []string{"prifly.json", cfg.RegistryFile, cfg.StateRoot, cfg.ArtifactRoot, cfg.WorkspaceRoot} {
		if private != "" && overlaps(path, private) {
			return true
		}
	}
	return false
}
