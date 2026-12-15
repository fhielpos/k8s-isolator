package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/fhielpos/k8s-isolator/internal/client"
	"github.com/fhielpos/k8s-isolator/internal/config"
	"github.com/fhielpos/k8s-isolator/internal/hardening"
	"github.com/fhielpos/k8s-isolator/internal/isolation"

	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

func main() {
	configFile := flag.String("f", "config.yaml", "config file (YAML)")
	interval := flag.Duration("interval", 30*time.Second, "time between reconciles, such as 30s or 1m")
	podCIDR := flag.String("pod-cidr", "", "cluster pod CIDR, such as 10.244.0.0/16; when set, isolated workloads keep traffic to and from outside the cluster")
	flag.Parse()

	if *interval <= 0 {
		slog.Error("interval must be greater than 0", "interval", *interval)
		os.Exit(1)
	}

	if *podCIDR != "" {
		if _, _, err := net.ParseCIDR(*podCIDR); err != nil {
			slog.Error("invalid pod CIDR", "podCIDR", *podCIDR, "err", err)
			os.Exit(1)
		}
	}

	c, err := client.NewClient()
	if err != nil {
		slog.Error("creating kubernetes client failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	// Reconcile right away, then on every tick until SIGTERM/SIGINT.
	for {
		// A failed reconcile is logged and retried on the next tick, so a bad
		// config doesn't crash the pod.
		if err := run(ctx, c, *configFile, *podCIDR); err != nil {
			slog.Error("reconcile failed", "err", err)
		}

		select {
		case <-ctx.Done():
			slog.Info("shutting down")
			return
		case <-ticker.C:
		}
	}
}

// run reads the config and reconciles it once. The config is read on every
// run so changes, such as an updated ConfigMap, are picked up without a restart.
func run(ctx context.Context, c kubernetes.Interface, file, podCIDR string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("reading config: %w", err)
	}

	cfg, err := config.Parse(data)
	if err != nil {
		return err
	}

	for _, req := range cfg.Isolate {
		res, err := isolation.Isolate(ctx, c, req, podCIDR)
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
