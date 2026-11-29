package Notifications

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

type nativeRecorder struct{ alerts []Alert }

func (n *nativeRecorder) Authorize() error { return nil }
func (n *nativeRecorder) Send(a Alert) error {
	n.alerts = append(n.alerts, a)
	return nil
}

func TestCommittedMessageUsesAgentNameAndActualText(t *testing.T) {
	db, err := Storage.Open(filepath.Join(t.TempDir(), "notifications.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveAgentProfile(Storage.AgentProfile{ID: "default", AgentName: "Teammate"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAccountEntitlements(`{}`, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertMessage(Storage.Message{ID: "message-1", AgentID: "default", Seq: 1, Role: "assistant", Kind: "", BlocksJSON: `[]`, Text: "  Hello\n\n  world.  ", Status: "complete", CreatedAt: 1, CompletedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAppSetting("argus-notifications", `{"desktop":true,"taskComplete":true,"agentMessages":true,"sounds":false}`); err != nil {
		t.Fatal(err)
	}
	native := &nativeRecorder{}
	core := &Shared.Core{DB: db}
	s := New(core, native, func() bool { return false })
	if err := s.deliver(Shared.ReceivedMessage{AgentID: "default", MessageID: "message-1", Category: Shared.ReplyArrival, Received: true}); err != nil {
		t.Fatal(err)
	}
	if len(native.alerts) != 1 {
		t.Fatalf("alerts=%+v", native.alerts)
	}
	a := native.alerts[0]
	if a.ID != "message-1" || a.Title != "Teammate" || a.Body != "Hello world." || !a.Silent {
		t.Fatalf("alert=%+v", a)
	}
	if strings.Contains(a.Title, "task") {
		t.Fatal("used task title")
	}
}

func TestQuietAndDisabledNotificationsAreSkipped(t *testing.T) {
	db, err := Storage.Open(filepath.Join(t.TempDir(), "notifications.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveAgentProfile(Storage.AgentProfile{ID: "default", AgentName: "Argus"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAccountEntitlements(`{}`, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertMessage(Storage.Message{ID: "message-1", AgentID: "default", Seq: 1, Role: "assistant", Kind: "", BlocksJSON: `[]`, Text: "hello", Status: "complete", CreatedAt: 1, CompletedAt: 1}); err != nil {
		t.Fatal(err)
	}
	native := &nativeRecorder{}
	s := New(&Shared.Core{DB: db}, native, nil)
	m := Shared.ReceivedMessage{AgentID: "default", MessageID: "message-1", Category: Shared.ReplyArrival, Received: true}
	if err := s.deliver(Shared.ReceivedMessage{AgentID: "default", MessageID: "message-1", Category: Shared.ReplyArrival, Received: true, Quiet: true}); err != nil {
		t.Fatal(err)
	}
	if len(native.alerts) != 0 {
		t.Fatalf("alerts=%+v", native.alerts)
	}
	if err := db.SetAppSetting("argus-notifications", `{"desktop":true,"agentMessages":false,"taskComplete":true}`); err != nil {
		t.Fatal(err)
	}
	if err := s.deliver(m); err != nil {
		t.Fatal(err)
	}
	if len(native.alerts) != 0 {
		t.Fatalf("alerts=%+v", native.alerts)
	}
}

func TestOpenReturnsOnlyPersistedMessageDestination(t *testing.T) {
	db, err := Storage.Open(filepath.Join(t.TempDir(), "notifications.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveAgentProfile(Storage.AgentProfile{ID: "default", AgentName: "Argus"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAccountEntitlements(`{}`, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertMessage(Storage.Message{ID: "message-1", AgentID: "default", Seq: 7, Role: "assistant", Kind: "", BlocksJSON: `[]`, Text: "hello", Status: "complete", CreatedAt: 1, CompletedAt: 1}); err != nil {
		t.Fatal(err)
	}
	core := &Shared.Core{DB: db}
	s := New(core, nil, nil)
	Open(s, "message-1")
	d, err := s.TakeOpen()
	if err != nil {
		t.Fatal(err)
	}
	if d == nil || d.AgentID != "default" || d.MessageID != "message-1" || d.Seq != 7 {
		t.Fatalf("destination=%+v", d)
	}
	again, err := s.TakeOpen()
	if err != nil {
		t.Fatal(err)
	}
	if again != nil {
		t.Fatalf("destination=%+v", again)
	}
}
