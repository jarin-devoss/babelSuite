package auth

import (
	"strings"
	"testing"
)

func TestResetMailRefusesAnAddressThatWouldAddAHeader(t *testing.T) {
	for name, addresses := range map[string][2]string{
		"in the recipient": {"noreply@example.com", "a@example.com\r\nBcc: other@example.com"},
		"in the sender":    {"noreply@example.com\r\nBcc: other@example.com", "a@example.com"},
		"no address":       {"noreply@example.com", "not an address"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, message, err := resetMail(addresses[0], addresses[1], "https://example.com/reset"); err == nil {
				t.Fatalf("built a message instead of refusing:\n%s", message)
			}
		})
	}
}

func TestResetMailKeepsASenderName(t *testing.T) {
	sender, recipient, message, err := resetMail("BabelSuite <noreply@example.com>", "a@example.com", "https://example.com/reset?token=t")
	if err != nil {
		t.Fatal(err)
	}
	if sender != "noreply@example.com" || recipient != "a@example.com" {
		t.Fatalf("envelope %q -> %q", sender, recipient)
	}
	for _, want := range []string{"To: <a@example.com>\r\n", "From: \"BabelSuite\" <noreply@example.com>\r\n", "https://example.com/reset?token=t"} {
		if !strings.Contains(string(message), want) {
			t.Errorf("message is missing %q:\n%s", want, message)
		}
	}
}
