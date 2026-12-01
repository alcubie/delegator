package store

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAddEventRoundTripsTheKindDetailAndTime(t *testing.T) {
	before := time.Now().UTC().Truncate(time.Second)
	s, id := oneTicket(t)

	if err := s.AddEvent(id, EventMerge, map[string]string{"into": "main", "commit": "abc"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.Events(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("events = %v, want one", got)
	}
	if got[0].Kind != EventMerge {
		t.Errorf("kind = %q, want %q", got[0].Kind, EventMerge)
	}
	var detail map[string]string
	if err := json.Unmarshal(got[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail["into"] != "main" || detail["commit"] != "abc" || len(detail) != 2 {
		t.Errorf("detail = %v, want into and commit", detail)
	}
	if got[0].At.Before(before) || got[0].At.After(time.Now()) {
		t.Errorf("at = %s, want between %s and now", got[0].At, before)
	}
}

func TestAddEventStoresAnEmptyObjectWithoutDetail(t *testing.T) {
	s, id := oneTicket(t)
	if err := s.AddEvent(id, EventMerge, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Events(id)
	if err != nil || len(got) != 1 {
		t.Fatalf("events = %v, err = %v", got, err)
	}
	if string(got[0].Detail) != "{}" {
		t.Errorf("detail = %s, want {}", got[0].Detail)
	}
}

func TestSetTitleRecordsOneRenameWithTheOldAndNewTitles(t *testing.T) {
	s, id := oneTicket(t)
	old, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.SetTitle(id, "A new name"); err != nil {
		t.Fatal(err)
	}

	got, err := s.Events(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != EventRename {
		t.Fatalf("events = %v, want one rename", got)
	}
	var detail map[string]string
	if err := json.Unmarshal(got[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail["from"] != old.Title || detail["to"] != "A new name" || len(detail) != 2 {
		t.Errorf("detail = %v, want from %q to %q", detail, old.Title, "A new name")
	}
}

func TestSetTitleToTheSameTitleRecordsNothing(t *testing.T) {
	s, id := oneTicket(t)
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.SetTitle(id, ticket.Title); err != nil {
		t.Fatal(err)
	}

	if got, err := s.Events(id); err != nil || len(got) != 0 {
		t.Errorf("events = %v, %v, want none", got, err)
	}
}
