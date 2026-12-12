package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/fhielpos/k8s-isolator/internal/client"
	"github.com/fhielpos/k8s-isolator/internal/isolation"
	"sigs.k8s.io/yaml"
)

func main() {
	config := flag.String("f", "/Users/franco/github/k8s-isolator/config.yaml", "isolation request file (YAML)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, *config); err != nil {
		slog.Error("isolate", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, file string) error {
	data, err := os.ReadFile(file)

	if err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	var req isolation.Request
	if err := yaml.UnmarshalStrict(data, &req); err != nil { // Strict: typos like "selectr" fail
		return fmt.Errorf("parse request: %w", err)
	}

	c, err := client.NewClient()
	if err != nil {
		return fmt.Errorf("kubernetes client: %w", err)
	}

	res, err := isolation.Isolate(ctx, c, req)
	if err != nil {
		return err
	}

	out, err := yaml.Marshal(res)
	if err != nil {
		return fmt.Errorf("print result: %w", err)
	}
	fmt.Print(string(out))
	return nil
}
