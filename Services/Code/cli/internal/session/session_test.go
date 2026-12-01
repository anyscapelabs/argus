package session

import "testing"

func TestSessionAppendListResume(t *testing.T) {
	t.Setenv("ARGUS_HOME", t.TempDir())
	cwd := t.TempDir()
	s, err := New(cwd, "m", "build")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMessage(msgUser("hello world")); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Messages()) != 1 {
		t.Fatalf("messages %d", len(loaded.Messages()))
	}
	infos, err := List(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) == 0 {
		t.Fatal("no sessions listed")
	}
	found, err := Find(cwd, s.Header.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found.Header.ID != s.Header.ID {
		t.Fatal("find by id")
	}
	if found.Messages()[0].Text != "hello world" {
		t.Fatal("text")
	}
}

func TestSecretNotPersisted(t *testing.T) {
	t.Setenv("ARGUS_HOME", t.TempDir())
	s, _ := New(t.TempDir(), "m", "build")
	_ = s.AppendMessage(msgUser("my key sk-ant-abcdefghijklmnop1234"))
	loaded, _ := Load(s.Path)
	if got := loaded.Messages()[0].Text; contains(got, "sk-ant-abcdefghijklmnop1234") {
		t.Fatal("secret persisted")
	}
}
