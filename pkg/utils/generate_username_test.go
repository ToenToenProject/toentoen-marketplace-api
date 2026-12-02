package utils

import "testing"

func TestGenerateCleanBaseUsernameAndFirstName(t *testing.T) {
	if got := GenerateCleanBaseUsername("gkmum1919@gmail.com"); got != "gkmum1919" {
		t.Errorf("GenerateCleanBaseUsername(email) = %q, want gkmum1919", got)
	}
	if got := GenerateCleanBaseUsername("081234567890"); got != "user7890" {
		t.Errorf("GenerateCleanBaseUsername(phone) = %q, want user7890", got)
	}
	if got := GenerateDefaultFirstName("gkmum1919@gmail.com"); got != "gkmum1919" {
		t.Errorf("GenerateDefaultFirstName(email) = %q, want gkmum1919", got)
	}
	if got := GenerateDefaultFirstName("081234567890"); got != "Pengguna" {
		t.Errorf("GenerateDefaultFirstName(phone) = %q, want Pengguna", got)
	}
}
