package main

import "testing"

func TestSignUpIsOffUnlessAskedFor(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Setenv("AUTH_SIGNUP_ENABLED", value)
		if got := signUpEnabled(); got != want {
			t.Errorf("AUTH_SIGNUP_ENABLED=%q: %v, want %v", value, got, want)
		}
	}
}
