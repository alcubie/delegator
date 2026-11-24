package store

import (
	"regexp"
	"testing"
)

func TestInstanceKeyIsStableAndDiffersBetweenDataDirectories(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.InstanceKey()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{10}$`).MatchString(key) {
		t.Fatalf("key = %q, want 10 hex characters", key)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if again, err := s.InstanceKey(); err != nil || again != key {
		t.Fatalf("key after reopen = %q, %v; want %q", again, err, key)
	}
	other, _ := emptyStore(t)
	if got, err := other.InstanceKey(); err != nil || got == key {
		t.Fatalf("key of another data directory = %q, %v; want a different key", got, err)
	}
}
