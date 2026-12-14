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
	"github.com/fhielpos/k8s-isolator/internal/config"
	"github.com/fhielpos/k8s-isolator/internal/hardening"
	"github.com/fhielpos/k8s-isolator/internal/isolation"

	"sigs.k8s.io/yaml"
)

func main() {
	configFile := flag.String("f", "config.yaml", "config file (YAML)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, *configFile); err != nil {
		slog.Error("run failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("reading config: %w", err)
	}

	cfg, err := config.Parse(data)
	if err != nil {
		return err
	}

	c, err := client.NewClient()
	if err != nil {
		return fmt.Errorf("creating kubernetes client: %w", err)
	}

	for _, req := range cfg.Isolate {
		res, err := isolation.Isolate(ctx, c, req)
		if err != nil {
			slog.Error("isolation failed", "name", req.Name, "err", err)
			continue
		}

		out, err := yaml.Marshal(res)
		if err != nil {
			return fmt.Errorf("printing result: %w", err)
		}

		fmt.Println("---")
		fmt.Print(string(out))
	}

	// A failing entry is logged and skipped so it doesn't block the others.
	for _, req := range cfg.Harden {
		res, err := hardening.Harden(ctx, c, req)
		if err != nil {
			slog.Error("hardening failed", "name", req.Name, "err", err)
			continue
		}

		out, err := yaml.Marshal(res)
		if err != nil {
			return fmt.Errorf("printing result: %w", err)
		}

		fmt.Println("---")
		fmt.Print(string(out))
	}

	res, err := isolation.Prune(ctx, c, cfg.Isolate)
	if err != nil {
		return fmt.Errorf("pruning: %w", err)
	}

	out, err := yaml.Marshal(res)
	if err != nil {
		return fmt.Errorf("printing result: %w", err)
	}

	fmt.Println("---")
	fmt.Print(string(out))

	return nil
}
