package runtime

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/stenhigh/prifly/internal/flow"
	"github.com/stenhigh/prifly/internal/local"
)

// OutputPort names an admitted candidate slot. All other parents use an exact ref.
type AttachmentCommand struct {
	SchemaVersion  string       `json:"schema_version"`
	CommandID      string       `json:"command_id"`
	RunID          string       `json:"run_id"`
	StepID         string       `json:"step_instance_id"`
	AttemptID      string       `json:"attempt_id"`
	EnvelopeDigest string       `json:"envelope_digest"`
	Parent         *ArtifactRef `json:"parent,omitempty"`
	OutputPort     string       `json:"output_port,omitempty"`
	Path           string       `json:"path,omitempty"`
	URL            string       `json:"url,omitempty"`
	Artifact       *ArtifactRef `json:"artifact,omitempty"`
	Name           string       `json:"name,omitempty"`
}

func ParseAttachment(data []byte) (AttachmentCommand, error) {
	var c AttachmentCommand
	digest, err := flow.Digest(attachmentContracts)
	if err != nil {
		return c, err
	}
	ref := flow.Ref{ID: "core:schema/attachment-command", Version: "1.0.0", Digest: digest}
	if err := flow.ValidateSchema(flow.Registry{ref: attachmentContracts}, ref, data); err != nil {
		return c, local.Reject("invalid_attachment", "attachment command does not match artifact-attachments/1")
	}
	err = decode(data, &c)
	return c, err
}

func availableAttachments(r Run, a *Attempt, links []Attachment) map[ArtifactRef]bool {
	allowed := map[ArtifactRef]bool{}
	for _, p := range a.Context.Inputs {
		allowed[p.Ref] = true
	}
	for _, p := range a.Context.Sources {
		allowed[p.Ref] = true
	}
	for _, p := range []*LocalPort{a.Context.Manifest, a.Context.Rendering} {
		if p != nil {
			allowed[p.Ref] = true
		}
	}
	// The envelope always carries its context manifest, including local-context/1.
	var env struct {
		Manifest ArtifactRef `json:"context_manifest_ref"`
	}
	if json.Unmarshal(a.Envelope, &env) == nil && env.Manifest.ArtifactID != "" {
		allowed[env.Manifest] = true
	}
	for _, publication := range r.ArtifactPublications {
		if publication.AttemptID == a.ID {
			allowed[publication.Artifact] = true
		}
	}
	changed := true
	for changed {
		changed = false
		for _, row := range links {
			row, ok := visibleAttachment(r, row)
			if ok && row.Ref != nil && allowed[row.Parent] && !allowed[*row.Ref] {
				allowed[*row.Ref] = true
				changed = true
			}
		}
	}
	return allowed
}

func (e *Engine) AttachSession(ctx context.Context, c AttachmentCommand) (local.ApplyResult, error) {
	control, version, err := e.ensureControl(ctx)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if !control.allows(e.owner, "project", e.Config.ID, ControlOperationAdmit) {
		return local.ApplyResult{}, local.Reject("object_access_denied", "session cannot attach in this project")
	}
	return e.attach(ctx, c, "", &local.ControlPin{Key: AuthorityControlKey, Version: version})
}

func (e *Engine) attach(ctx context.Context, c AttachmentCommand, token string, sessionPin *local.ControlPin) (local.ApplyResult, error) {
	invalid := func() (local.ApplyResult, error) {
		return local.ApplyResult{}, local.Reject("invalid_attachment", "select one accessible parent or output port and one path, URL or artifact")
	}
	sources := 0
	for _, present := range []bool{c.Path != "", c.URL != "", c.Artifact != nil} {
		if present {
			sources++
		}
	}
	if c.SchemaVersion != attachmentVersion || c.CommandID == "" || (c.Parent != nil) == (c.OutputPort != "") || sources != 1 || len(c.Path) > 2048 || len(c.URL) > 2048 || len(c.Name) > 256 || c.Path != "" && !attachmentPath(c.Path) || c.URL != "" && !attachmentURL(c.URL) {
		return invalid()
	}
	r, _, err := e.load(ctx, c.RunID)
	if err != nil {
		if sessionPin != nil && errors.Is(err, local.ErrRunRetired) {
			return local.ApplyResult{}, err
		}
		return local.ApplyResult{}, local.Reject("publisher_forbidden", "attempt unavailable")
	}
	pub := PublishCommand{RunID: c.RunID, StepID: c.StepID, AttemptID: c.AttemptID, EnvelopeDigest: c.EnvelopeDigest}
	var a *Attempt
	var activation *Activation
	if sessionPin != nil {
		a, activation, err = sessionPublisherAttempt(r, e.owner, pub)
	} else {
		a, activation, err = publisherAttempt(r, token, pub)
	}
	if err != nil {
		return local.ApplyResult{}, err
	}
	check := func(r *Run, obs Observation) error {
		var err error
		ref := r.Steps[a.StepID].Ref
		if sessionPin != nil {
			_, _, err = currentSessionPublisher(r, e.owner, pub, ref, activation.InvocationID, activation.StageID, obs)
		} else {
			_, _, err = currentPublisher(*r, token, pub, ref, activation.InvocationID, activation.StageID, obs)
		}
		if err == nil && (r.restrictedFor(activation.InvocationID) || r.cancelRequestedFor(activation.InvocationID) || r.Attempts[a.ID].Status == "stopping") {
			return local.Reject("publication_restricted", "attempt is stopping")
		}
		return err
	}
	actor := "attachment:" + a.ID
	const event = "artifact.attached"
	// Ask the command store before touching a mutable file. An exact retry can
	// replay its receipt after the file disappears, or even after settlement.
	need := errors.New("attachment material required")
	pre, err := e.applyControlled(ctx, sessionPin, actor, c.CommandID, c.RunID, event, c, nil, local.CommandPublication, func(r *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
		if err := check(r, obs); err != nil {
			return local.Change{}, err
		}
		return local.Change{}, need
	})
	if !errors.Is(err, need) {
		return pre, err
	}
	index, err := e.readAttachments(ctx, r)
	if err != nil {
		return local.ApplyResult{}, err
	}
	if index.SchemaVersion == "" {
		return local.ApplyResult{}, local.Reject("unsupported_attachment", "Run predates attachment capture")
	}
	allowed := availableAttachments(r, a, index.Attach)
	row := Attachment{Attempt: a.ID, Origin: "agent", Output: c.OutputPort, Name: c.Name}
	if c.Parent != nil {
		if !allowed[*c.Parent] {
			return invalid()
		}
		row.Parent = *c.Parent
	} else {
		plan, err := r.planFor(activation.InvocationID)
		if err != nil {
			return local.ApplyResult{}, err
		}
		if _, ok := plan.Steps[activation.StageID].Outputs[c.OutputPort]; !ok {
			return invalid()
		}
	}
	if c.Artifact != nil {
		if !allowed[*c.Artifact] || c.Parent != nil && *c.Parent == *c.Artifact {
			return invalid()
		}
		art, err := e.artifactMetadata(*c.Artifact)
		if err != nil {
			return local.ApplyResult{}, err
		}
		row.Ref = c.Artifact
		row.Media = art.MediaType
		row.Size = art.SizeBytes
		if row.Name == "" {
			row.Name = art.ID
		}
	} else {
		row.Target = c.Path
		if row.Target == "" {
			row.Target = c.URL
		}
		if row.Name == "" {
			row.Name = row.Target
		}
		row, err = e.captureLink(r.ID, a.Workspace, "", row, newAttachmentBudget(index.Attach))
		if err != nil {
			return local.ApplyResult{}, err
		}
		if row.Reason == "attachment_budget_exhausted" {
			return local.ApplyResult{}, local.Reject("attachment_budget_exhausted", "Run attachment limit reached")
		}
		if row.Reason != "" {
			return local.ApplyResult{}, local.Reject("attachment_unavailable", row.Reason)
		}
	}
	encoded, err := canonical(row)
	if err != nil {
		return local.ApplyResult{}, err
	}
	return e.applyWithReadCut(ctx, nil, sessionPin, nil, nil, nil, nil, actor, c.CommandID, c.RunID, event, c, nil, local.CommandPublication, func(r *Run, _ local.Snapshot, obs Observation) (local.Change, error) {
		if err := check(r, obs); err != nil {
			return local.Change{}, err
		}
		return local.Change{RequireStorageBudget: true, Events: []local.EventInput{{Type: event, Version: 1, Data: encoded}}, Result: encoded}, nil
	}, attachmentWrite(r, []Attachment{row}, false, true))
}
