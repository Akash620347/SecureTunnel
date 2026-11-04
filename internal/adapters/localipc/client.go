package localipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"
)

type Client struct {
	conn    net.Conn
	token   string
	mu      sync.Mutex
	AgentID string
}

func Dial(ctx context.Context, address, token string, registration any) (*Client, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errors.New("invalid host IPC endpoint")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("host IPC must be loopback")
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp4", address)
	if err != nil {
		return nil, err
	}
	client := &Client{conn: conn, token: token}
	var agent struct {
		AgentID string `json:"agentId"`
	}
	if err = client.Call("register_agent", registration, &agent); err != nil {
		conn.Close()
		return nil, err
	}
	if agent.AgentID == "" {
		conn.Close()
		return nil, errors.New("missing host registration")
	}
	client.AgentID = agent.AgentID
	return client, nil
}
func (c *Client) Call(method string, params any, result any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if method == "propose_question" || method == "propose_reply" {
		var proposal map[string]any
		if json.Unmarshal(data, &proposal) != nil || proposal == nil {
			return &RPCError{Code: "INVALID_PARAMS", Message: "Proposal arguments must be an object."}
		}
		if _, supplied := proposal["sourceAgentId"]; !supplied {
			proposal["sourceAgentId"] = c.AgentID
		}
		data, err = json.Marshal(proposal)
		if err != nil {
			return err
		}
	}
	c.conn.SetDeadline(time.Now().Add(30 * time.Second))
	defer c.conn.SetDeadline(time.Time{})
	if err = WriteFrame(c.conn, request{Token: c.token, Method: method, Params: data}); err != nil {
		return err
	}
	raw, err := ReadFrame(c.conn)
	if err != nil {
		return err
	}
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err = json.Unmarshal(raw, &reply); err != nil {
		return err
	}
	if reply.Error != nil {
		return reply.Error
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply.Result, result)
}
func (c *Client) Close() error { return c.conn.Close() }
