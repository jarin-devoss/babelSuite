package mocking

import "testing"

// @gen renders in a header the same way it does in the body: headers go
// through the identical renderSchemaValue path (renderSchemaHeaders calls
// it exactly as renderSchemaBody does), but no example used one yet.
// Confirmed here before identity-broker's set-cookie header was changed to
// use it, per 5.1 of the remote-agent plan.
func TestAGeneratedValueRendersInAHeader(t *testing.T) {
	t.Parallel()
	examples, err := parseSchemaExamplesFromCUE(`
examples: {
  "login": {
    dispatch: []
    requestSchema: {
      headers: {}
      body: null
    }
    responseSchema: {
      status: "200"
      mediaType: "application/json"
      headers: {
        "set-cookie": string @gen(kind="string", prefix="bs_session=", length=16)
      }
      body: {ok: true}
    }
  }
}
`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(examples) != 1 {
		t.Fatalf("got %d examples, want 1", len(examples))
	}

	first := renderSchemaHeaders(examples[0].Response.Headers, map[string]any{}).Get("set-cookie")
	second := renderSchemaHeaders(examples[0].Response.Headers, map[string]any{}).Get("set-cookie")
	if first == "" || second == "" {
		t.Fatalf("set-cookie did not render: %q, %q", first, second)
	}
	if first == second {
		t.Fatalf("a generated header value did not change between calls: %q both times", first)
	}
	const want = "bs_session="
	if len(first) <= len(want) || first[:len(want)] != want {
		t.Errorf("set-cookie %q does not start with %q", first, want)
	}
}
