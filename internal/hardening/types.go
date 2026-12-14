package hardening

import corev1 "k8s.io/api/core/v1"

const (
	DefaultCPURequest    = "50m"
	DefaultMemoryRequest = "64Mi"
	DefaultMemoryLimit   = "128Mi"
)

type Request struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dryRun"`
	Target Target `json:"target"`
	// Resources overrides the default requests/limits. nil means use the defaults.
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

type Target struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
}

type Result struct {
	Name    string   `json:"name"`
	DryRun  bool     `json:"dryRun"`
	Target  Target   `json:"target"`
	Changes []Change `json:"changes"`
}

type Action string

const (
	ActionSet  Action = "set"  // field was unset, we set it
	ActionKeep Action = "keep" // field was already set, left unchanged
	ActionSkip Action = "skip" // field was unset, but setting it would conflict
)

type Change struct {
	Container string `json:"container,omitempty"` // empty for pod-level fields
	Field     string `json:"field"`
	Action    Action `json:"action"`
	Value     string `json:"value"` // the value set, or the existing value kept
}
