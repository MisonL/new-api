package common

import (
	"strings"
	"testing"
)

func TestSendEmailRejectsHeaderInjection(t *testing.T) {
	oldFrom, oldName, oldAccount := SMTPFrom, SystemName, SMTPAccount
	t.Cleanup(func() {
		SMTPFrom, SystemName, SMTPAccount = oldFrom, oldName, oldAccount
	})
	SMTPFrom = "noreply@example.com"
	SMTPAccount = "noreply@example.com"
	SystemName = "New API"

	for _, receiver := range []string{
		"user@example.com\r\nBcc: attacker@example.com",
		"user@example.com\nBcc: attacker@example.com",
	} {
		err := SendEmail("subject", receiver, "body")
		if err == nil || !strings.Contains(err.Error(), "invalid email header value") {
			t.Fatalf("receiver %q: err = %v, want invalid email header value", receiver, err)
		}
	}

	SystemName = "New API\r\nBcc: attacker@example.com"
	if err := SendEmail("subject", "user@example.com", "body"); err == nil || !strings.Contains(err.Error(), "invalid email header value") {
		t.Fatalf("system name injection: err = %v, want invalid email header value", err)
	}
}
