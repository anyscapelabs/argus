package relevance

import (
	"testing"
)

func TestAddAndPersist(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if err := s.AddPreference("Use named exports; no default exports.", "style", "project", "explicit"); err != nil {
		t.Fatal(err)
	}
	all := s.All()
	if len(all) != 1 {
		t.Fatalf("len %d", len(all))
	}
	if all[0].Category != "style" || all[0].Source != "explicit" {
		t.Fatalf("%+v", all[0])
	}
	if s.SystemBlock() == "" {
		t.Fatal("expected system block")
	}
	// reload
	s2 := Open(dir)
	if len(s2.All()) != 1 {
		t.Fatal("not persisted")
	}
}

func TestRejectSecret(t *testing.T) {
	s := Open(t.TempDir())
	if err := s.AddPreference("my key sk-ant-abcdefghijklmnop1234", "other", "project", "explicit"); err == nil {
		t.Fatal("should reject secret")
	}
}

func TestCaptureFromUserText(t *testing.T) {
	got := CaptureFromUserText("I prefer tabs over spaces", "project")
	if len(got) == 0 {
		t.Fatal("expected capture")
	}
}

func TestForgetAndPin(t *testing.T) {
	s := Open(t.TempDir())
	_ = s.AddPreference("x", "other", "project", "explicit")
	id := s.All()[0].ID
	_ = s.SetPinned(id, true)
	if !s.All()[0].Pinned {
		t.Fatal("pin")
	}
	_ = s.Forget(id)
	if len(s.All()) != 0 {
		t.Fatal("forget")
	}
}
