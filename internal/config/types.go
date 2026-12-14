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
	return cfg, nil
}
