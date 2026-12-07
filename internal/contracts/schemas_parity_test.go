package contracts

import (
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"bitrail/templates"
)

var firstFencedJSONBlockRe = regexp.MustCompile("(?s)```json\\s*\\n(.*?)\\n```")

// TestContractSchemasMatchGoStructsAndTemplates enforces a single source of truth across:
//  1. Go contract structs (json tags),
//  2. Native JSON Schemas in schemas.go (SpecJSONSchema, ReviewJSONSchema, ConsolidationJSONSchema, IntentIRJSONSchema), and
//  3. First fenced ```json example blocks in templates/skills/phases/{discovery,spec,critic,consolidate}.md.
func TestContractSchemasMatchGoStructsAndTemplates(t *testing.T) {
	t.Run("schemas_match_go_structs", func(t *testing.T) {
		cases := []struct {
			name       string
			schemaJSON string
			structType reflect.Type
		}{
			{name: "Spec", schemaJSON: SpecJSONSchema, structType: reflect.TypeOf(Spec{})},
			{name: "ReviewReport", schemaJSON: ReviewJSONSchema, structType: reflect.TypeOf(ReviewReport{})},
			{name: "ConsolidationReport", schemaJSON: ConsolidationJSONSchema, structType: reflect.TypeOf(ConsolidationReport{})},
			{name: "IntentIR", schemaJSON: IntentIRJSONSchema, structType: reflect.TypeOf(IntentIR{})},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var schema struct {
					Properties map[string]json.RawMessage `json:"properties"`
					Required   []string                   `json:"required"`
				}
				if err := json.Unmarshal([]byte(tc.schemaJSON), &schema); err != nil {
					t.Fatalf("unmarshal %s JSON schema: %v", tc.name, err)
				}
				if len(schema.Properties) == 0 {
					t.Fatalf("%s JSON schema has empty properties map", tc.name)
				}

				structFields := structJSONFieldNames(t, tc.structType)
				schemaFields := make(map[string]bool, len(schema.Properties))
				for k := range schema.Properties {
					schemaFields[k] = true
				}

				assertFieldSetParity(t, tc.name+" Go struct", structFields, tc.name+" JSON schema properties", schemaFields)

				for _, req := range schema.Required {
					if !schemaFields[req] {
						t.Errorf("%s schema required field %q missing from properties", tc.name, req)
					}
					if !structFields[req] {
						t.Errorf("%s schema required field %q missing from Go struct", tc.name, req)
					}
				}
			})
		}
	})

	t.Run("templates_match_go_structs", func(t *testing.T) {
		cases := []struct {
			name         string
			templatePath string
			structType   reflect.Type
		}{
			{name: "discovery", templatePath: "skills/phases/discovery.md", structType: reflect.TypeOf(QuestionsReport{})},
			{name: "spec", templatePath: "skills/phases/spec.md", structType: reflect.TypeOf(Spec{})},
			{name: "critic", templatePath: "skills/phases/critic.md", structType: reflect.TypeOf(ReviewReport{})},
			{name: "consolidate", templatePath: "skills/phases/consolidate.md", structType: reflect.TypeOf(ConsolidationReport{})},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rawBytes, err := templates.FS.ReadFile(tc.templatePath)
				if err != nil {
					t.Fatalf("read template %s: %v", tc.templatePath, err)
				}
				jsonPayload := extractFirstFencedJSON(t, tc.templatePath, string(rawBytes))

				var example map[string]any
				if err := json.Unmarshal([]byte(jsonPayload), &example); err != nil {
					t.Fatalf("%s first fenced json block is invalid JSON: %v\npayload:\n%s", tc.templatePath, err, jsonPayload)
				}

				templateFields := make(map[string]bool, len(example))
				for k := range example {
					templateFields[k] = true
				}
				structFields := structJSONFieldNames(t, tc.structType)

				assertFieldSetParity(t, tc.templatePath+" JSON example", templateFields, tc.structType.Name()+" Go struct", structFields)
			})
		}
	})
}

func extractFirstFencedJSON(t *testing.T, sourceName, markdown string) string {
	t.Helper()
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	matches := firstFencedJSONBlockRe.FindStringSubmatch(normalized)
	if len(matches) != 2 {
		t.Fatalf("%s: no fenced ```json block found", sourceName)
	}
	return strings.TrimSpace(matches[1])
}

func structJSONFieldNames(t *testing.T, typ reflect.Type) map[string]bool {
	t.Helper()
	if typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		t.Fatalf("expected struct type, got %s", typ.Kind())
	}

	fields := make(map[string]bool, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			if f.Anonymous {
				for k := range structJSONFieldNames(t, f.Type) {
					fields[k] = true
				}
				continue
			}
			name = f.Name
		}
		fields[name] = true
	}
	return fields
}

func assertFieldSetParity(t *testing.T, leftName string, left map[string]bool, rightName string, right map[string]bool) {
	t.Helper()
	var missingInRight []string
	for k := range left {
		if !right[k] {
			missingInRight = append(missingInRight, k)
		}
	}
	sort.Strings(missingInRight)
	for _, k := range missingInRight {
		t.Errorf("field %q present in %s is missing from %s", k, leftName, rightName)
	}

	var missingInLeft []string
	for k := range right {
		if !left[k] {
			missingInLeft = append(missingInLeft, k)
		}
	}
	sort.Strings(missingInLeft)
	for _, k := range missingInLeft {
		t.Errorf("field %q present in %s is missing from %s", k, rightName, leftName)
	}
}
