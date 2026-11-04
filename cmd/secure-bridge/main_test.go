package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type ownerStub struct{ calls int }

func (s *ownerStub) CallOwner(method string, params json.RawMessage) (any, error) {
	s.calls++
	return map[string]string{"state": "ready"}, nil
}
func TestInvalidOwnerJSONDoesNotDispatch(t *testing.T) {
	var out bytes.Buffer
	stub := &ownerStub{}
	if err := serve(strings.NewReader("not json\n{\"id\":1,\"method\":\"snapshot\",\"params\":{}}\n"), &out, stub); err != nil {
		t.Fatal(err)
	}
	if stub.calls != 1 {
		t.Fatal("invalid owner request dispatched")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "INVALID_REQUEST") || !strings.Contains(lines[1], "ready") {
		t.Fatalf("invalid IPC responses %s", out.String())
	}
}
func TestOwnerResponseLimitRejectsBeforeWritingPayload(t *testing.T) {
	var output bytes.Buffer
	response := ownerResponse{ID: json.RawMessage("7"), Result: map[string]string{"private": "DO_NOT_PARTIALLY_WRITE" + strings.Repeat("a", 500)}}
	if err := writeOwnerResponse(&output, response, 200); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "DO_NOT_PARTIALLY_WRITE") || !strings.Contains(output.String(), "SIZE_LIMIT") {
		t.Fatalf("oversize result disclosed: %s", output.String())
	}
	if !json.Valid(bytes.TrimSpace(output.Bytes())) {
		t.Fatal("owner response not one valid JSON line")
	}
}
