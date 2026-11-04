package interop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"
)

type process struct {
	input   io.WriteCloser
	output  *json.Decoder
	command *exec.Cmd
	nextID  int
}

func start(t *testing.T, exe string, args, env []string) *process {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	command := exec.CommandContext(ctx, exe, args...)
	command.Env = append(os.Environ(), env...)
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err = command.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	p := &process{input: input, output: json.NewDecoder(output), command: command}
	t.Cleanup(func() { input.Close(); cancel(); command.Wait() })
	return p
}
func (p *process) rpc(t *testing.T, method string, params any, mcp bool) json.RawMessage {
	t.Helper()
	p.nextID++
	request := map[string]any{"id": p.nextID, "method": method, "params": params}
	if mcp {
		request["jsonrpc"] = "2.0"
	}
	if err := json.NewEncoder(p.input).Encode(request); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := p.output.Decode(&reply); err != nil {
		t.Fatalf("%s response: %v", method, err)
	}
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		t.Fatalf("%s: %s", method, reply.Error)
	}
	return reply.Result
}

type snapshot struct {
	SessionID string `json:"sessionId"`
	Agents    []struct {
		AgentID string `json:"agentId"`
		PeerID  string `json:"peerId"`
	} `json:"agents"`
	Messages []struct {
		MessageID      string `json:"messageId"`
		ReplyTo        string `json:"replyTo"`
		ConversationID string `json:"conversationId"`
		State          string `json:"state"`
	} `json:"messages"`
	Proposals []struct {
		ProposalID string `json:"proposalId"`
		Digest     string `json:"digest"`
		State      string `json:"state"`
	} `json:"proposals"`
	Runtime struct {
		Endpoint     string `json:"endpoint"`
		Fingerprint  string `json:"fingerprint"`
		HostEndpoint string `json:"hostEndpoint"`
		HostToken    string `json:"hostToken"`
	} `json:"runtime"`
}

func snap(t *testing.T, p *process) snapshot {
	t.Helper()
	var result snapshot
	if err := json.Unmarshal(p.rpc(t, "snapshot", map[string]any{}, false), &result); err != nil {
		t.Fatal(err)
	}
	return result
}
func until(t *testing.T, p *process, condition func(snapshot) bool) snapshot {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		value := snap(t, p)
		if condition(value) {
			return value
		}
		if time.Now().After(deadline) {
			t.Fatal("runtime condition timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTwoBridgeProcessesAndMCPExchangeApprovedQuestionAndReply(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	suffix := ""
	if goruntime.GOOS == "windows" {
		suffix = ".exe"
	}
	goExe := filepath.Join(goruntime.GOROOT(), "bin", "go"+suffix)
	for _, name := range []string{"secure-bridge", "secure-mcp"} {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		command := exec.CommandContext(ctx, goExe, "build", "-o", filepath.Join(bin, name+suffix), "./cmd/"+name)
		command.Dir = root
		output, buildErr := command.CombinedOutput()
		cancel()
		if buildErr != nil {
			t.Fatalf("build %s: %v %s", name, buildErr, output)
		}
	}
	a := start(t, filepath.Join(bin, "secure-bridge"+suffix), []string{"--owner", "Akash"}, nil)
	b := start(t, filepath.Join(bin, "secure-bridge"+suffix), []string{"--owner", "Maya"}, nil)
	firstA := snap(t, a)
	firstB := snap(t, b)
	if firstA.SessionID == firstB.SessionID || firstA.Runtime.Fingerprint == firstB.Runtime.Fingerprint {
		t.Fatal("independent bridge identities collided")
	}
	var remote struct {
		AgentID string `json:"agentId"`
	}
	json.Unmarshal(b.rpc(t, "register_agent", map[string]string{"hostKind": "Claude-compatible test adapter", "ownerLabel": "Maya"}, false), &remote)
	mcp := start(t, filepath.Join(bin, "secure-mcp"+suffix), []string{"--host", "MCP test host", "--owner", "Akash"}, []string{"SECURE_HOST_ENDPOINT=" + firstA.Runtime.HostEndpoint, "SECURE_HOST_TOKEN=" + firstA.Runtime.HostToken})
	mcp.rpc(t, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "Secure process test", "version": "1"}}, true)
	json.NewEncoder(mcp.input).Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	b.rpc(t, "trust_peer", map[string]string{"fingerprint": firstA.Runtime.Fingerprint}, false)
	a.rpc(t, "pair_peer", map[string]string{"endpoint": firstB.Runtime.Endpoint, "fingerprint": firstB.Runtime.Fingerprint}, false)
	until(t, a, func(s snapshot) bool { return len(s.Agents) == 2 })
	until(t, b, func(s snapshot) bool { return len(s.Agents) == 2 })
	propose := func(body string) {
		result := mcp.rpc(t, "tools/call", map[string]any{"name": "secure_propose_question", "arguments": map[string]string{"recipientAgentId": remote.AgentID, "topic": "Session expiry", "body": body}}, true)
		var tool struct {
			IsError bool `json:"isError"`
		}
		json.Unmarshal(result, &tool)
		if tool.IsError {
			t.Fatalf("MCP proposal failed: %s", result)
		}
	}
	propose("Do not disclose this denied question.")
	pending := snap(t, a)
	if len(pending.Proposals) != 1 {
		t.Fatal("MCP did not produce owner review")
	}
	denied := pending.Proposals[0]
	a.rpc(t, "deny_proposal", map[string]string{"proposalId": denied.ProposalID, "digest": denied.Digest}, false)
	if len(snap(t, b).Messages) != 0 {
		t.Fatal("denied question disclosed")
	}
	propose("Why did the expiry behavior change?")
	pending = snap(t, a)
	var proposalID, digest string
	for _, p := range pending.Proposals {
		if p.State == "awaiting_owner" {
			proposalID = p.ProposalID
			digest = p.Digest
		}
	}
	if proposalID == "" {
		t.Fatal("no pending question")
	}
	a.rpc(t, "approve_proposal", map[string]string{"proposalId": proposalID, "digest": digest}, false)
	received := until(t, b, func(s snapshot) bool { return len(s.Messages) == 1 })
	question := received.Messages[0]
	var localID string
	for _, agent := range pending.Agents {
		if agent.PeerID == "" {
			localID = agent.AgentID
		}
	}
	value := b.rpc(t, "propose_reply", map[string]string{"sourceAgentId": remote.AgentID, "recipientAgentId": localID, "topic": "Session expiry", "body": "Expiry is checked against the issued-at window.", "conversationId": question.ConversationID, "replyTo": question.MessageID}, false)
	var reply struct {
		ProposalID string `json:"proposalId"`
		Digest     string `json:"digest"`
	}
	json.Unmarshal(value, &reply)
	b.rpc(t, "approve_proposal", map[string]string{"proposalId": reply.ProposalID, "digest": reply.Digest}, false)
	until(t, a, func(s snapshot) bool { return len(s.Messages) == 2 })
	inbox := mcp.rpc(t, "tools/call", map[string]any{"name": "secure_inbox_poll", "arguments": map[string]int{"limit": 32}}, true)
	var content struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if json.Unmarshal(inbox, &content) != nil || content.IsError || len(content.Content) == 0 {
		t.Fatalf("invalid inbox: %s", inbox)
	}
	if !json.Valid([]byte(content.Content[0].Text)) {
		t.Fatal("MCP did not return structured poll data")
	}
	var polled []struct {
		ReplyTo string `json:"replyTo"`
		Payload struct {
			Body string `json:"body"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(content.Content[0].Text), &polled); err != nil || len(polled) != 1 || polled[0].ReplyTo != question.MessageID || polled[0].Payload.Body != "Expiry is checked against the issued-at window." {
		t.Fatalf("MCP did not receive correlated reply: %s", content.Content[0].Text)
	}
	var explanationID string
	for _, message := range snap(t, a).Messages {
		if message.ReplyTo == question.MessageID {
			explanationID = message.MessageID
		}
	}
	followupResult := mcp.rpc(t, "tools/call", map[string]any{"name": "secure_propose_reply", "arguments": map[string]string{"recipientAgentId": remote.AgentID, "topic": "Session expiry", "body": "Should I preserve that issued-at assumption?", "conversationId": question.ConversationID, "replyTo": explanationID}}, true)
	var followupTool struct {
		IsError bool `json:"isError"`
	}
	json.Unmarshal(followupResult, &followupTool)
	if followupTool.IsError {
		t.Fatalf("followup rejected: %s", followupResult)
	}
	for _, p := range snap(t, a).Proposals {
		if p.State == "awaiting_owner" {
			a.rpc(t, "approve_proposal", map[string]string{"proposalId": p.ProposalID, "digest": p.Digest}, false)
		}
	}
	withFollowup := until(t, b, func(s snapshot) bool { return len(s.Messages) == 3 })
	foundFollowup := false
	for _, message := range withFollowup.Messages {
		if message.ReplyTo == explanationID {
			foundFollowup = true
		}
	}
	if !foundFollowup {
		t.Fatal("approved followup lost its reply correlation")
	}
	// Restart establishes a fresh identity and cannot restore the old inbox or reviews.
	a.command.Process.Kill()
	restarted := start(t, filepath.Join(bin, "secure-bridge"+suffix), []string{"--owner", "Akash"}, nil)
	fresh := snap(t, restarted)
	if fresh.SessionID == firstA.SessionID || fresh.Runtime.Fingerprint == firstA.Runtime.Fingerprint || len(fresh.Messages) != 0 || len(fresh.Proposals) != 0 {
		t.Fatal("restart retained session data")
	}
	fmt.Println("two independent bridge processes + MCP: denial, approved question/reply/followup, correlation and restart verified")
}
