package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"securetunnel/internal/adapters/host"
	"securetunnel/internal/adapters/localipc"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Secure MCP:", err)
		os.Exit(1)
	}
}
func run() error {
	endpoint := flag.String("endpoint", os.Getenv("SECURE_HOST_ENDPOINT"), "Host-only loopback endpoint from Secure settings")
	token := flag.String("token", os.Getenv("SECURE_HOST_TOKEN"), "Session token (prefer SECURE_HOST_TOKEN environment variable)")
	kind := flag.String("host", "MCP host", "Host display label")
	owner := flag.String("owner", "Local owner", "Owner display label")
	flag.Parse()
	if *endpoint == "" || *token == "" {
		return fmt.Errorf("start Secure and configure SECURE_HOST_ENDPOINT and SECURE_HOST_TOKEN from owner settings")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := localipc.Dial(ctx, *endpoint, *token, map[string]string{"hostKind": *kind, "ownerLabel": *owner})
	if err != nil {
		return fmt.Errorf("local host connection failed")
	}
	defer client.Close()
	return host.Serve(os.Stdin, os.Stdout, client)
}
