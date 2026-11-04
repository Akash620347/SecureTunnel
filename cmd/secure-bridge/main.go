// secure-bridge's stdin/stdout are exclusively the native owner's private IPC.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"unicode/utf8"

	"securetunnel/internal/adapters/localipc"
	secureruntime "securetunnel/internal/runtime"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Secure bridge stopped:", err)
		os.Exit(1)
	}
}
func run() error {
	listenDefault := os.Getenv("SECURE_LISTEN_ADDRESS")
	if listenDefault == "" {
		listenDefault = "127.0.0.1:0"
	}
	owner := flag.String("owner", "Local owner", "Owner display label")
	listen := flag.String("listen", listenDefault, "Explicit private LAN IP:port, or loopback for local tests")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	runtime, err := secureruntime.New(ctx, secureruntime.Config{OwnerLabel: *owner, ListenAddress: *listen})
	if err != nil {
		return err
	}
	defer runtime.Close()
	return serve(os.Stdin, os.Stdout, runtime)
}

type ownerCaller interface {
	CallOwner(string, json.RawMessage) (any, error)
}

const maxOwnerResponseBytes = 64 * 1024 * 1024

type ownerResponse struct {
	ID     json.RawMessage    `json:"id"`
	Result any                `json:"result,omitempty"`
	Error  *localipc.RPCError `json:"error,omitempty"`
}

func writeOwnerResponse(output io.Writer, response ownerResponse, maxBytes int) error {
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if len(data)+1 > maxBytes {
		response.Result = nil
		response.Error = &localipc.RPCError{Code: "SIZE_LIMIT", Message: "The owner response exceeds this session's IPC limit."}
		data, err = json.Marshal(response)
		if err != nil {
			return err
		}
	}
	if _, err = io.Copy(output, bytes.NewReader(data)); err != nil {
		return err
	}
	_, err = io.WriteString(output, "\n")
	return err
}

func serve(input io.Reader, output io.Writer, runtime ownerCaller) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), localipc.MaxFrameBytes)
	for scanner.Scan() {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		var response ownerResponse
		response.ID = json.RawMessage("null")
		if !utf8.Valid(scanner.Bytes()) || json.Unmarshal(scanner.Bytes(), &request) != nil || len(request.ID) == 0 || request.Method == "" {
			response.Error = &localipc.RPCError{Code: "INVALID_REQUEST", Message: "Expected a bounded owner command."}
		} else {
			response.ID = request.ID
			value, err := runtime.CallOwner(request.Method, request.Params)
			if err != nil {
				response.Error = localipc.SafeError(err)
			} else {
				response.Result = value
			}
		}
		if err := writeOwnerResponse(output, response, maxOwnerResponseBytes); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("owner input exceeded bounds or failed: %w", err)
	}
	return nil
}
