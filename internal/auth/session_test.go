package auth

import "testing"

func TestSessionCreateAndValid(t *testing.T) {
	s := NewSessionStore()
	token, err := s.Create()
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if token == "" {
		t.Fatal("Create returned an empty token")
	}
	if !s.Valid(token) {
		t.Error("Valid(token) = false right after Create")
	}
}

func TestSessionValidRejectsUnknownOrEmpty(t *testing.T) {
	s := NewSessionStore()
	if s.Valid("") {
		t.Error("Valid(\"\") = true, want false")
	}
	if s.Valid("never-issued") {
		t.Error("Valid(unknown token) = true, want false")
	}
}

func TestSessionDelete(t *testing.T) {
	s := NewSessionStore()
	token, err := s.Create()
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s.Delete(token)
	if s.Valid(token) {
		t.Error("Valid(token) = true after Delete")
	}
}

func TestSessionTokensAreUnique(t *testing.T) {
	s := NewSessionStore()
	a, err := s.Create()
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	b, err := s.Create()
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if a == b {
		t.Error("two consecutive Create calls returned the same token")
	}
}
