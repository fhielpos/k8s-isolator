package isolation

import (
	networkingv1 "k8s.io/api/networking/v1"
)

const (
	NamePrefix          = "isolate-"
	ManagedByLabel      = "app.kubernetes.io/managed-by"
	ManagedByLabelValue = "k8s-isolator"
	IsolationIDLabel    = "k8s-isolator.io/isolation-id"
)

type Request struct {
	Name    string   `json:"name"`
	DryRun  bool     `json:"dryRun"`
	Enforce bool     `json:"enforce"`
	A       Workload `json:"a"`
	B       Workload `json:"b"`
}

type Workload struct {
	Namespace string            `json:"namespace"`
	Selector  map[string]string `json:"selector"`
}

type Options struct {
	DryRun, Enforce bool
}

type Result struct {
	Name    string   `json:"name"`
	DryRun  bool     `json:"dryRun"`
	Changes []Change `json:"changes"`
}

type Action string

const (
	ActionCreate  Action = "create"
	ActionModify  Action = "modify"
	ActionDelete  Action = "delete"
	ActionRestore Action = "restore"
)

type Change struct {
	Action    Action                      `json:"action"`
	Namespace string                      `json:"namespace"`
	Name      string                      `json:"name"`
	Policy    *networkingv1.NetworkPolicy `json:"policy,omitempty"`
}
