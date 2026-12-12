package mocking

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A mock may answer with markup, and a browser sent to it must not run that as a
// page of this server.
func TestAMockAnswerCannotBeRunAsAPage(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeResult(recorder, &Result{
		Status:    http.StatusOK,
		MediaType: "text/html",
		Body:      []byte("<script>alert(1)</script>"),
		Headers:   http.Header{"Content-Security-Policy": {"default-src *"}},
	})

	response := recorder.Result()
	if got := response.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := response.Header.Values("Content-Security-Policy"); len(got) != 1 || got[0] != "sandbox" {
		t.Errorf("Content-Security-Policy = %q, want only sandbox: the suite's own header must not widen it", got)
	}
	if got := response.Header.Get("Content-Type"); got != "text/html" {
		t.Errorf("Content-Type = %q, the suite's type must be kept", got)
	}
}
