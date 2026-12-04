package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

// Markdown destinations precede bare names so a labelled link produces one entry.
var attachmentToken = regexp.MustCompile(`!?\[[^\]\n]*\]\((?:<([^>\n]+)>|((?:\\.|[^()\s]|\([^()\s]*\))+))(?:\s+"[^"\n]*")?\)|(?m:^\s*\[[^\]\n]+\]:\s*(?:<([^>\n]+)>|(\S+)))|[A-Za-z][A-Za-z0-9+.-]*://[^\s<>"\x60]+|(?:[A-Za-z]:[\\/]|\\\\)[^\s<>"\x60]+|/?(?:[\pL\pN_./~-]+/)*[\pL\pN_.-]+\.[\pL][\pL\pN]{0,11}(?:#[\pL\pN_-]+)?|(?:[\pL\pN_.-]+/)+`)
var attachmentFence = regexp.MustCompile("(?ms)^ {0,3}(?:```[^\n]*\n.*?(?:^ {0,3}```[^\n]*$|\\z)|~~~[^\n]*\n.*?(?:^ {0,3}~~~[^\n]*$|\\z))")

// Keep delimiters that are part of a URL, such as the title in "/topic_(one)".
func trimAttachmentPunctuation(target string) string {
	for {
		target = strings.TrimRight(target, ".,;:!?")
		if strings.HasSuffix(target, ")") && strings.Count(target, ")") > strings.Count(target, "(") ||
			strings.HasSuffix(target, "]") && strings.Count(target, "]") > strings.Count(target, "[") {
			target = target[:len(target)-1]
			continue
		}
		return target
	}
}

func attachmentCandidates(a Artifact, data []byte) ([]Attachment, string, bool) {
	var rows []Attachment
	var base string
	more := false
	add := func(field, s string) {
		if len(s) > 1<<20 {
			s = s[:1<<20]
			more = true
		}
		s = attachmentFence.ReplaceAllString(s, " ")
		for _, m := range attachmentToken.FindAllStringSubmatch(s, 129) {
			if len(rows) >= 128 {
				more = true
				return
			}
			target := trimAttachmentPunctuation(m[0])
			for _, destination := range m[1:] {
				if destination != "" {
					target = strings.ReplaceAll(destination, `\ `, " ")
					break
				}
			}
			if len(target) > 2048 || target == "" || strings.HasPrefix(target, "#") {
				continue
			}
			rows = append(rows, Attachment{Parent: a.Ref(), Origin: "text", Field: field, Name: target, Target: target})
		}
	}
	var walk func(any, string)
	walk = func(value any, pointer string) {
		if len(rows) >= 128 {
			more = true
			return
		}
		switch v := value.(type) {
		case string:
			add(pointer, v)
		case []any:
			for i, item := range v {
				walk(item, fmt.Sprintf("%s/%d", pointer, i))
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				if k == "reference" && pointer == "" && base != "" {
					continue
				}
				walk(v[k], pointer+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k))
			}
		}
	}
	if a.Format == "json" {
		var value any
		if json.Unmarshal(data, &value) == nil {
			if obj, ok := value.(map[string]any); ok {
				if path, ok := obj["reference"].(string); ok && !attachmentURL(path) && filepath.Ext(path) == "" && attachmentPath(strings.TrimSuffix(path, "/")) {
					base = strings.TrimSuffix(path, "/")
				}
			}
			walk(value, "")
		}
	} else if utf8.Valid(data) && !strings.ContainsRune(string(data), 0) && (strings.HasPrefix(a.MediaType, "text/") || a.MediaType == "application/octet-stream" || strings.Contains(a.MediaType, "json")) {
		add("", string(data))
	}
	return rows, base, more
}

func (e *Engine) captureArtifactLinks(run, root, documentDir string, a Artifact, data []byte, attempt, output string, budget *attachmentBudget) ([]Attachment, bool, error) {
	// A sealed workspace manifest already has exact file refs. Its provenance
	// authenticates those refs; a user-authored JSON object cannot grant access
	// just by spelling an artifact ID in a field.
	if a.SchemaRef != nil && a.SchemaRef.ID == flow.WorkspaceTreeManifestSchemaID {
		var manifest WorkspaceTreeManifest
		if err := decode(data, &manifest); err == nil && validateWorkspaceTreeManifest(manifest) == nil {
			var rows []Attachment
			var more bool
			for i, entry := range manifest.Files {
				row := Attachment{Parent: a.Ref(), Attempt: attempt, Output: output, Origin: "text", Field: fmt.Sprintf("/files/%d/path", i), Name: entry.Path, Target: entry.Path}
				if slices.Contains(a.Provenance, entry.Ref) {
					child, err := e.artifactMetadata(entry.Ref)
					if err != nil {
						return nil, false, err
					}
					ref := entry.Ref
					row.Ref = &ref
					row.Media, row.Size = child.MediaType, child.SizeBytes
				} else {
					row.Reason = "file_unavailable"
				}
				if budget.reserve(row) {
					rows = append(rows, row)
				} else {
					more = true
				}
			}
			return rows, more, nil
		}
	}
	rows, base, truncated := attachmentCandidates(a, data)
	if base == "" {
		base = documentDir
	}
	var accepted []Attachment
	for _, row := range rows {
		row.Attempt, row.Output = attempt, output
		captured, err := e.captureLink(run, root, base, row, budget)
		if err != nil {
			return nil, false, err
		}
		if captured.Reason == "attachment_budget_exhausted" || captured.Ref == nil && !budget.reserve(captured) {
			truncated = true
			continue
		}
		accepted = append(accepted, captured)
	}
	return accepted, truncated, nil
}

// Source files select the document directory within the authorized root. A
// project launch can read its frozen input from a checkout and run in a claim.
func attachmentDocumentBase(root, project, authority, source string) (string, string) {
	if source == "" || source == "-" {
		return root, ""
	}
	if root == "" {
		// Low-level Start reads relative inputs from its selected authority.
		// Only documents under that root can select adjacent source files.
		root = authority
	}
	if !filepath.IsAbs(source) {
		source = filepath.Join(authority, source)
	}
	if project == "" {
		project = root
	}
	relative, err := filepath.Rel(project, source)
	if err != nil || !attachmentPath(relative) {
		return "", ""
	}
	dir := filepath.Dir(relative)
	if dir == "." {
		dir = ""
	}
	return root, dir
}

// Only a live repository claim authorizes collection from that repository.
// A missing claim leaves URL references usable and file references diagnostic.
func (e *Engine) attachmentWorkspace(ctx context.Context, run, workspace string, session *SessionHandoff) string {
	if session == nil || session.ClaimID == "" {
		return workspace
	}
	binding, err := e.prepareClaimRunBinding(ctx, run, session.ClaimID, session.ClaimGeneration)
	if err != nil {
		return ""
	}
	root, err := e.claimWorkspacePath(binding.Claim)
	if err != nil {
		return ""
	}
	return root
}

func (e *Engine) captureInputAttachments(ctx context.Context, r Run, attempt, workspace string, session *SessionHandoff, manifest ContextManifest) ([]local.AuthorityMutation, error) {
	seen := map[ArtifactRef]bool{r.Brief: true}
	for _, ref := range r.Inputs {
		seen[ref] = true
	}
	for _, prev := range r.Attempts {
		for _, port := range prev.Context.Inputs {
			seen[port.Ref] = true
		}
		for _, port := range prev.Context.Sources {
			seen[port.Ref] = true
		}
		if prev.Accepted != nil {
			for _, ref := range prev.Accepted.Outputs {
				seen[ref] = true
			}
		}
	}
	ports := slices.Clone(manifest.Sources)
	for _, key := range slices.Sorted(maps.Keys(manifest.Inputs)) {
		ports = append(ports, manifest.Inputs[key])
	}
	var parents []ArtifactRef
	for _, port := range ports {
		if !seen[port.Ref] {
			parents = append(parents, port.Ref)
			seen[port.Ref] = true
		}
	}
	if len(parents) == 0 {
		return nil, nil
	}
	index, err := e.readAttachments(ctx, r)
	if err != nil || index.SchemaVersion == "" {
		return nil, err
	}
	root := e.attachmentWorkspace(ctx, r.ID, workspace, session)
	budget := newAttachmentBudget(index.Attach)
	var rows []Attachment
	var truncated bool
	for _, ref := range parents {
		parent, data, err := e.Artifact(ref)
		if err != nil {
			return nil, err
		}
		found, more, err := e.captureArtifactLinks(r.ID, root, "", parent, data, attempt, "", budget)
		if err != nil {
			return nil, err
		}
		rows = append(rows, found...)
		truncated = truncated || more
	}
	if len(rows) == 0 && !truncated {
		return nil, nil
	}
	return []local.AuthorityMutation{attachmentWrite(r, rows, truncated, false)}, nil
}

func (e *Engine) captureOutputAttachments(ctx context.Context, r Run, a *Attempt, pending *PendingAcceptance) ([]local.AuthorityMutation, error) {
	index, err := e.readAttachments(ctx, r)
	if err != nil || index.SchemaVersion == "" {
		return nil, err
	}
	root := e.attachmentWorkspace(ctx, r.ID, a.Workspace, a.Session)
	var result Result
	if err := decode(a.Candidate, &result); err != nil {
		return nil, err
	}
	budget := newAttachmentBudget(index.Attach)
	var rows []Attachment
	var truncated bool
	for _, port := range slices.Sorted(maps.Keys(result.Outputs)) {
		var data []byte
		var art Artifact
		if pending != nil {
			art = pending.PreparedArtifacts[port]
			data, err = e.Blobs.Read(local.BlobRef{Digest: art.Digest, Size: art.SizeBytes})
		} else {
			art, data, err = e.Artifact(result.Outputs[port])
		}
		if err != nil {
			return nil, err
		}
		found, more, err := e.captureArtifactLinks(r.ID, root, "", art, data, a.ID, port, budget)
		if err != nil {
			return nil, err
		}
		rows = append(rows, found...)
		truncated = truncated || more
	}
	if len(rows) == 0 && !truncated {
		return nil, nil
	}
	return []local.AuthorityMutation{attachmentWrite(r, rows, truncated, false)}, nil
}

func (e *Engine) capturePublishedAttachments(ctx context.Context, run Run, a *Attempt, parent Artifact, data []byte) ([]local.AuthorityMutation, error) {
	index, err := e.readAttachments(ctx, run)
	if err != nil || index.SchemaVersion == "" {
		return nil, err
	}
	rows, more, err := e.captureArtifactLinks(run.ID, e.attachmentWorkspace(ctx, run.ID, a.Workspace, a.Session), "", parent, data, a.ID, "", newAttachmentBudget(index.Attach))
	if err != nil || len(rows) == 0 && !more {
		return nil, err
	}
	for i := range rows {
		rows[i].Publication = true
	}
	return []local.AuthorityMutation{attachmentWrite(run, rows, more, false)}, nil
}
