package host

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type fakeBridge struct{ method string }

func (f *fakeBridge) Call(method string, params any, result any) error {
	f.method = method
	raw, _ := json.Marshal(map[string]string{"proposalId": "proposal-1", "state": "awaiting_owner"})
	return json.Unmarshal(raw, result)
}

func TestMCPNegotiatesAndNeverOffersApproval(t *testing.T) {
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-11-25\"}}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n")
	var out bytes.Buffer
	if err := Serve(input, &out, &fakeBridge{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("notification wrote output: %s", out.String())
	}
	var init map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
		t.Fatal(err)
	}
	if init["result"].(map[string]any)["protocolVersion"] != "2025-11-25" {
		t.Fatal(init)
	}
	if strings.Contains(lines[1], "approve_proposal") {
		t.Fatal("agent can discover approval tool")
	}
	if !strings.Contains(lines[1], "secure_propose_question") {
		t.Fatal("missing question tool")
	}
}

func TestMCPQuestionStaysPendingAndRequiresInitialization(t *testing.T) {
	var out bytes.Buffer
	bridge := &fakeBridge{}
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":0,\"method\":\"tools/list\"}\n{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-11-25\"}}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"secure_propose_question\",\"arguments\":{\"recipientAgentId\":\"remote\",\"topic\":\"Review\",\"body\":\"Why?\"}}}\n")
	if err := Serve(input, &out, bridge); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if !strings.Contains(lines[0], "error") {
		t.Fatal("pre-init allowed")
	}
	if bridge.method != "propose_question" {
		t.Fatalf("wrong tool routed: %s", bridge.method)
	}
	if !strings.Contains(lines[2], "awaiting_owner") {
		t.Fatal("pending review lost")
	}
}
