package mocking

import "testing"

// A request field a call must have is written as CUE writes a required field.
func TestARequiredFieldInACUEBodyIsReadAsRequiredAndAnOptionalOneIsLeftOut(t *testing.T) {
	examples, err := parseSchemaExamplesDocument(`
examples: "a": {
	requestSchema: body: {
		returnId!: string
		note?:     string
		reason:    "damaged"
	}
	responseSchema: status: "200"
}`)
	if err != nil || len(examples) != 1 {
		t.Fatalf("examples = %v, err = %v", examples, err)
	}
	body, _ := examples[0].Request.Body.(map[string]any)
	properties, _ := body["properties"].(map[string]any)
	if _, ok := properties["returnId"]; !ok {
		t.Errorf("returnId! is missing from the properties: %v", properties)
	}
	if _, ok := properties["note"]; ok {
		t.Errorf("an optional field note? must be left out, as it always was: %v", properties)
	}
	required, _ := body["required"].([]any)
	if len(required) != 1 || required[0] != "returnId" {
		t.Errorf("required = %v, want only returnId: a field with a value (reason) is an example, not a requirement", body["required"])
	}
}

// A .cue file that happens to be JSON is CUE like any other: the engine no longer reads it
// as a JSON Schema, where "required" was a list.
func TestAnAnswersFileThatIsJSONIsNotReadAsAJSONSchema(t *testing.T) {
	examples, err := parseSchemaExamplesDocument(`{"examples": {"a": {
		"requestSchema": {"body": {"type": "object", "required": ["x"], "properties": {"x": {"type": "string"}}}},
		"responseSchema": {"status": "200"}}}}`)
	if err != nil || len(examples) != 1 {
		t.Fatalf("examples = %v, err = %v", examples, err)
	}
	body, _ := examples[0].Request.Body.(map[string]any)
	if body["required"] != nil {
		t.Errorf("required = %v: a JSON Schema's required list is no longer a requirement", body["required"])
	}
}
