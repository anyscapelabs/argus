package secrets

import "testing"

func TestResolveEnvReference(t *testing.T) {
	Set("ARGUS_TEST_KEY", "secret-value-1234")
	if got := Resolve("key=${ARGUS_TEST_KEY}!"); got != "key=secret-value-1234!" {
		t.Fatalf("got %q", got)
	}
	if got := Resolve("env:ARGUS_TEST_KEY"); got != "secret-value-1234" {
		t.Fatalf("got %q", got)
	}
	if got := Resolve("plain"); got != "plain" {
		t.Fatalf("got %q", got)
	}
}

func TestIsEnvReference(t *testing.T) {
	if !IsEnvReference("${X}") || !IsEnvReference("env:X") || !IsEnvReference("") {
		t.Fatal("expected env reference")
	}
	if IsEnvReference("literal-secret") {
		t.Fatal("literal is not reference")
	}
}

func TestContainsSecret(t *testing.T) {
	if !ContainsSecret("my key is sk-ant-abcdefghijklmnop1234") {
		t.Fatal("should detect anthropic key")
	}
	if !ContainsSecret("ghp_aaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatal("should detect github token")
	}
	if ContainsSecret("hello world") {
		t.Fatal("false positive")
	}
}

func TestRedact(t *testing.T) {
	Set("MY_SECRET", "supersecretvalue123")
	out := Redact("token supersecretvalue123 here")
	if out == "token supersecretvalue123 here" {
		t.Fatal("not redacted")
	}
}

func TestIsProtectedPath(t *testing.T) {
	for _, p := range []string{".env", ".env.local", "/repo/.git", "x/.ssh/id_rsa", "secrets.txt"} {
		if !IsProtectedPath(p) {
			t.Fatalf("expected protected %q", p)
		}
	}
	if IsProtectedPath("src/main.go") {
		t.Fatal("not protected")
	}
}

func TestDotEnvParse(t *testing.T) {
	parseDotEnv("A=1\n# comment\nB=\"two\"\nexport C=3\n")
	if Get("A") != "1" || Get("B") != "two" || Get("C") != "3" {
		t.Fatalf("parse failed: %v", loaded)
	}
}
