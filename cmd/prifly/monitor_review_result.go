package main

import (
	"encoding/hex"
	"encoding/json"

	prifly "github.com/stenhigh/prifly/internal/runtime"
)

// Full reads the three receipts that the final step and the review actually
// shared. Only their schema identities and the bounded presentation fields
// cross the catalog boundary. The renderer knows which schemas it can label.
type monitorReviewDocuments struct {
	Attempt      string `json:"attempt"`
	FinalStep    string `json:"final_step"`
	ReviewStep   string `json:"review_step"`
	GateSchema   string `json:"gate_schema"`
	BeforeSchema string `json:"before_schema"`
	AfterSchema  string `json:"after_schema"`
}

func monitorReviewResult(round *prifly.MonitorRoundResult, artifact func(prifly.ArtifactRef) (prifly.Artifact, []byte, error)) *monitorReviewDocuments {
	final := round.Final
	gate := round.Outputs["gate"]
	before, after := final.Inputs["implementation"], final.Outputs["implementation"]
	if final.Verdict != "pass" || gate == (prifly.ArtifactRef{}) || gate != final.Inputs["gate"] || before == (prifly.ArtifactRef{}) || after == (prifly.ArtifactRef{}) || after != round.Outputs["implementation"] {
		return nil
	}
	reviewStep := ""
	for _, other := range round.Other {
		if other.Outputs["gate"] == gate && other.Inputs["implementation"] == before {
			if reviewStep != "" || other.Definition.ID == "" {
				return nil
			}
			reviewStep = other.Definition.ID
		}
	}
	if reviewStep == "" || final.Definition.ID == "" {
		return nil
	}
	read := func(ref prifly.ArtifactRef, value any) string {
		a, data, err := artifact(ref)
		if err != nil || a.SchemaRef == nil || json.Unmarshal(data, value) != nil {
			return ""
		}
		return a.SchemaRef.ID
	}
	var report struct {
		Gate string `json:"gate"`
	}
	gateSchema := read(gate, &report)
	if gateSchema == "" || report.Gate != "review" {
		return nil
	}
	implementation := func(ref prifly.ArtifactRef) string {
		var doc struct {
			Head string `json:"head_commit"`
		}
		schema := read(ref, &doc)
		if len(doc.Head) != 40 {
			return ""
		}
		if _, err := hex.DecodeString(doc.Head); err != nil {
			return ""
		}
		return schema
	}
	b, a := implementation(before), implementation(after)
	if b == "" || a == "" {
		return nil
	}
	return &monitorReviewDocuments{Attempt: final.AttemptID, FinalStep: final.Definition.ID, ReviewStep: reviewStep, GateSchema: gateSchema, BeforeSchema: b, AfterSchema: a}
}
