package setting

import "testing"

func TestSensitiveWordsDefaultIsEmpty(t *testing.T) {
	if len(SensitiveWords) != 0 {
		t.Fatalf("SensitiveWords default length = %d, want 0", len(SensitiveWords))
	}
}
