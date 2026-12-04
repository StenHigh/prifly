package main

import (
	prifly "github.com/stenhigh/prifly/internal/runtime"
	"reflect"
)

func runRetirementSchema() ([]byte, error) {
	g := generator{defs: map[string]any{}}
	review := reflect.TypeFor[prifly.RunRetirementReview]()
	result := reflect.TypeFor[prifly.RunRetirementResult]()
	for _, t := range []reflect.Type{review, result} {
		g.defs[t.Name()] = g.schema(t)
		name := "runtime_" + t.Name()
		g.property(name, "review_digest", map[string]any{"type": "string", "pattern": "^sha256:[a-f0-9]{64}$"})
	}
	g.property("runtime_RunRetirementReview", "schema_version", map[string]any{"const": "run-retirement-review/1"})
	g.property("runtime_RunRetirementReview", "generation", map[string]any{"enum": []int{0, 1}})
	g.property("runtime_RunRetirementReview", "runs", map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer", "minimum": 1}})
	g.property("runtime_RunRetirementReview", "protected", map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}})
	g.property("runtime_RunRetirementResult", "schema_version", map[string]any{"const": "run-retirement-result/1"})
	g.property("runtime_RunRetirementResult", "generation", map[string]any{"const": 1})
	for _, field := range []string{"cut", "history_bytes"} {
		g.property("runtime_RunRetirementReview", field, map[string]any{"type": "integer", "minimum": 0})
	}
	g.property("runtime_RunRetirementReview", "epoch", map[string]any{"type": "integer", "minimum": 1})
	g.property("runtime_RunRetirementResult", "deleted_runs", map[string]any{"type": "integer", "minimum": 0})
	return schemaBytes(map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$id": "urn:prifly:run-retirement:1", "$defs": g.defs, "x-prifly-contracts": []string{review.Name(), result.Name()}})
}
