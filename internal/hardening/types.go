package hardening

type Request struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dryRun"`
	Target Target `json:"target"`
}

type Target struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
}

type Result struct {
	Name    string   `json:"name"`
	DryRun  bool     `json:"dryRun"`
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
