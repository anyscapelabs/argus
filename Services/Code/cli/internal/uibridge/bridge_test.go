package uibridge

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"argus-code/internal/app"
	"argus-code/internal/permissions"
	"argus-code/internal/tools"
)

func TestProtocolEmit(t *testing.T) {
	var out bytes.Buffer
	b := &Bridge{app: &app.App{}, out: &out, permWait: map[string]chan permissions.Decision{}}
	b.emit("hello", HelloData{ProtocolVersion: ProtocolVersion, Product: "Argus"})
	sc := bufio.NewScanner(&out)
	if !sc.Scan() {
		t.Fatal("expected line")
	}
	var env Envelope
	if err := json.Unmarshal(sc.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != "hello" || env.V != ProtocolVersion {
		t.Fatalf("unexpected env: %+v", env)
	}
}

func TestPermissionRoundTrip(t *testing.T) {
	var out bytes.Buffer
	b := &Bridge{app: &app.App{}, out: &out, permWait: map[string]chan permissions.Decision{}}
	go func() {
		time.Sleep(20 * time.Millisecond)
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		var env Envelope
		_ = json.Unmarshal([]byte(lines[len(lines)-1]), &env)
		var req PermissionRequestData
		_ = json.Unmarshal(env.Data, &req)
		b.respondPermission(req.RequestID, permissions.Allow)
	}()
	dec := b.requestPermission("turn-1", permissions.Action{Tool: "bash", Command: "echo hi"})
	if dec != permissions.Allow {
		t.Fatalf("expected allow, got %s", dec)
	}
}

func TestUIAdapters(t *testing.T) {
	var out bytes.Buffer
	b := &Bridge{app: &app.App{}, out: &out, permWait: map[string]chan permissions.Decision{}}
	ui := NewUI(b)
	ui.SetTurn("turn-1")
	ui.Thinking("hmm")
	ui.StreamText("hi")
	ui.ToolStart("bash", `{"command":"ls"}`)
	ui.ToolResult("bash", tools.Result{Content: "ok"})
	if out.Len() == 0 {
		t.Fatal("expected output")
	}
}
