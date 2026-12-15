// Package protected lists the namespaces the controller must never change.
package protected

import (
	"errors"
	"slices"
)

// ErrNamespace is returned when a request targets a protected namespace.
var ErrNamespace = errors.New("namespace is protected")

// namespaces are system namespaces: isolating or hardening workloads in them
// can break the whole cluster, such as cutting DNS or the control plane.
var namespaces = []string{"kube-system", "kube-public", "kube-node-lease"}

// IsNamespace reports whether ns is protected.
func IsNamespace(ns string) bool {
	return slices.Contains(namespaces, ns)
}
