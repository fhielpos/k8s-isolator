package config

import (
	"fmt"

	"github.com/fhielpos/k8s-isolator/internal/hardening"
	"github.com/fhielpos/k8s-isolator/internal/isolation"
	"sigs.k8s.io/yaml"
)

type Config struct {
	Isolate []isolation.Request `json:"isolate"`
	Harden  []hardening.Request `json:"harden"`
}

func Parse(data []byte) (Config, error) {
	var cfg Config
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parsing config: %w", err)
	}
	if err := validate(cfg); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

// validate rejects isolate entries that would select too much or collide:
// an empty namespace means every namespace, an empty selector selects every
// pod in the namespace, and two entries with the same name share policy names.
func validate(cfg Config) error {
	names := map[string]bool{}
	for i, req := range cfg.Isolate {
		if req.Name == "" {
			return fmt.Errorf("isolate[%d]: name is required", i)
		}
		if names[req.Name] {
			return fmt.Errorf("isolate[%d]: duplicate name %q", i, req.Name)
		}
		names[req.Name] = true

		for _, s := range []struct {
			side string
			w    isolation.Workload
		}{{"a", req.A}, {"b", req.B}} {
			if s.w.Namespace == "" {
				return fmt.Errorf("isolate %q: %s.namespace is required", req.Name, s.side)
			}
			if len(s.w.Selector) == 0 {
				return fmt.Errorf("isolate %q: %s.selector is required", req.Name, s.side)
			}
		}
	}
	return nil
}
