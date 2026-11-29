package Responsibility

import (
	"path/filepath"
	"testing"

	"github.com/anyscapelabs/argus/Storage"
)

func openTestDB(t *testing.T) *Storage.DB {
	t.Helper()
	db, err := Storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestEveryAllowedTransitionPassesEveryOtherFails(t *testing.T) {
	statuses := []string{
		Storage.RespDraft, Storage.RespActive, Storage.RespWaiting, Storage.RespWaitingApproval,
		Storage.RespBlocked, Storage.RespPaused, Storage.RespCompleted, Storage.RespCancelled,
	}
	if len(statuses) != 8 {
		t.Fatalf("expected 8 states, got %d", len(statuses))
	}
	for _, from := range statuses {
		for _, to := range statuses {
			allowed := Allowed(from, to)
			if from == to && allowed {
				t.Fatalf("self transition %s→%s allowed", from, to)
			}
			// only active can complete
			if to == Storage.RespCompleted && from != Storage.RespActive && allowed {
				t.Fatalf("%s→completed allowed; only active can complete", from)
			}
			// terminal states have no outgoing edges
			if Storage.ResponsibilityTerminal(from) && allowed {
				t.Fatalf("terminal %s has outgoing edge to %s", from, to)
			}
		}
	}
	// spot checks
	must := [][2]string{
		{Storage.RespDraft, Storage.RespActive},
		{Storage.RespActive, Storage.RespWaiting},
		{Storage.RespWaiting, Storage.RespActive},
		{Storage.RespActive, Storage.RespWaitingApproval},
		{Storage.RespWaitingApproval, Storage.RespActive},
		{Storage.RespWaitingApproval, Storage.RespBlocked},
		{Storage.RespActive, Storage.RespBlocked},
		{Storage.RespBlocked, Storage.RespActive},
		{Storage.RespActive, Storage.RespPaused},
		{Storage.RespWaiting, Storage.RespPaused},
		{Storage.RespPaused, Storage.RespActive},
		{Storage.RespPaused, Storage.RespWaiting},
		{Storage.RespActive, Storage.RespCompleted},
		{Storage.RespActive, Storage.RespCancelled},
		{Storage.RespBlocked, Storage.RespCancelled},
		{Storage.RespPaused, Storage.RespCancelled},
		{Storage.RespDraft, Storage.RespCancelled},
	}
	for _, e := range must {
		if !Allowed(e[0], e[1]) {
			t.Fatalf("expected allowed %s→%s", e[0], e[1])
		}
	}
	deny := [][2]string{
		{Storage.RespCompleted, Storage.RespActive},
		{Storage.RespCancelled, Storage.RespActive},
		{Storage.RespDraft, Storage.RespCompleted},
		{Storage.RespWaiting, Storage.RespCompleted},
		{Storage.RespWaitingApproval, Storage.RespCompleted},
		{Storage.RespBlocked, Storage.RespCompleted},
		{Storage.RespPaused, Storage.RespCompleted},
		{Storage.RespDraft, Storage.RespWaiting},
		{Storage.RespBlocked, Storage.RespWaiting},
		{Storage.RespWaiting, Storage.RespWaitingApproval},
	}
	for _, e := range deny {
		if Allowed(e[0], e[1]) {
			t.Fatalf("expected denied %s→%s", e[0], e[1])
		}
	}
}

func TestTransitionVersionConflictRejected(t *testing.T) {
	db := openTestDB(t)
	r := Storage.Responsibility{ID: "r1", AgentID: "a", Title: "Follow up with John", Goal: "get a reply", Status: Storage.RespActive}
	if err := Storage.InsertResponsibility(db.SQL(), r); err != nil {
		t.Fatal(err)
	}
	stale := r
	r.Status = Storage.RespWaiting
	if err := Storage.SaveResponsibility(db.SQL(), &r, Storage.RespActive); err != nil {
		t.Fatal(err)
	}
	if err := Storage.SaveResponsibility(db.SQL(), &stale, Storage.RespWaiting); err != Storage.ErrStale {
		t.Fatalf("stale write: %v", err)
	}
	if err := Storage.SaveResponsibility(db.SQL(), &r, Storage.RespActive); err != Storage.ErrStale {
		t.Fatalf("wrong from: %v", err)
	}
}
