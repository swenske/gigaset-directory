package auth

import "testing"

func TestHashAndVerifySecret(t *testing.T) {
	hash, err := hashSecret("correct horse battery staple")
	if err != nil {
		t.Fatalf("hashSecret: %v", err)
	}
	if !verifySecret("correct horse battery staple", hash) {
		t.Error("verifySecret rejected the correct password")
	}
	if verifySecret("wrong password", hash) {
		t.Error("verifySecret accepted an incorrect password")
	}
}

func TestHashSecretIsSalted(t *testing.T) {
	a, err := hashSecret("same password")
	if err != nil {
		t.Fatalf("hashSecret: %v", err)
	}
	b, err := hashSecret("same password")
	if err != nil {
		t.Fatalf("hashSecret: %v", err)
	}
	if a == b {
		t.Error("two hashes of the same password were identical - salt isn't varying")
	}
}

func TestVerifySecretRejectsMalformed(t *testing.T) {
	tests := []string{
		"",
		"not-the-right-format",
		"pbkdf2-sha256$notanumber$salt$hash",
		"pbkdf2-sha256$600000$not-base64!$hash",
		"wrong-algo$600000$c2FsdA$aGFzaA",
	}
	for _, encoded := range tests {
		if verifySecret("anything", encoded) {
			t.Errorf("verifySecret(%q) = true, want false", encoded)
		}
	}
}
