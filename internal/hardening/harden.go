package hardening

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/fhielpos/k8s-isolator/internal/protected"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

// Harden sets hardened securityContext fields and resources on a target's Deployment.
// Fields that are already set are left unchanged and recorded as kept.
func Harden(ctx context.Context, c kubernetes.Interface, req Request) (Result, error) {
	res := Result{Name: req.Name, DryRun: req.DryRun, Target: req.Target}

	// Validate target Kind since only Deployment is supported for now
	if req.Target.Kind != "Deployment" {
		return res, fmt.Errorf("target kind %q is not supported yet, please use Deployment", req.Target.Kind)
	}

	if protected.IsNamespace(req.Target.Namespace) {
		return res, fmt.Errorf("%w: %s", protected.ErrNamespace, req.Target.Namespace)
	}

	orig, err := c.AppsV1().Deployments(req.Target.Namespace).Get(ctx, req.Target.Name, metav1.GetOptions{})
	if err != nil {
		return res, fmt.Errorf("getting Deployment %s/%s: %w", req.Target.Namespace, req.Target.Name, err)
	}

	hardened := orig.DeepCopy()
	spec := &hardened.Spec.Template.Spec

	// Set SecurityContext
	res.Changes = append(res.Changes, hardenPod(spec)...)
	res.Changes = append(res.Changes, hardenContainers(spec.InitContainers, spec.SecurityContext)...)
	res.Changes = append(res.Changes, hardenContainers(spec.Containers, spec.SecurityContext)...)

	// Set Resources
	want := defaultResources()
	// Override defines if an already existing Resource or Limit should be modified or not
	override := req.Resources != nil
	if override {
		want = *req.Resources
	}
	res.Changes = append(res.Changes, hardenResources(spec.InitContainers, want, override)...)
	res.Changes = append(res.Changes, hardenResources(spec.Containers, want, override)...)

	// Nothing to set: skip the update so we don't write (or roll out) for no reason.
	if !hasSet(res.Changes) {
		return res, nil
	}

	updateOpts := metav1.UpdateOptions{}
	if req.DryRun {
		updateOpts.DryRun = []string{metav1.DryRunAll}
	}

	if _, err := c.AppsV1().Deployments(hardened.Namespace).Update(ctx, hardened, updateOpts); err != nil {
		return res, fmt.Errorf("updating Deployment %s/%s: %w", hardened.Namespace, hardened.Name, err)
	}

	return res, nil
}

// hardenPod fills unset pod-level securityContext fields
func hardenPod(spec *corev1.PodSpec) []Change {
	var changes []Change

	if spec.SecurityContext == nil {
		spec.SecurityContext = &corev1.PodSecurityContext{}
	}
	sc := spec.SecurityContext

	if sc.SeccompProfile == nil {
		sc.SeccompProfile = &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}
		changes = append(changes, Change{Field: "seccompProfile", Action: ActionSet, Value: string(corev1.SeccompProfileTypeRuntimeDefault)})
	} else {
		changes = append(changes, Change{Field: "seccompProfile", Action: ActionKeep, Value: string(sc.SeccompProfile.Type)})
	}

	return changes
}

// hardenContainers fills unset securityContext fields on every container.
// cs shares its backing array with the Deployment, so &cs[i] edits it in place.
// pod is the pod-level securityContext, needed for fields containers inherit.
func hardenContainers(cs []corev1.Container, pod *corev1.PodSecurityContext) []Change {
	var changes []Change

	for i := range cs {
		ctr := &cs[i]

		if ctr.SecurityContext == nil {
			ctr.SecurityContext = &corev1.SecurityContext{}
		}
		sc := ctr.SecurityContext

		// allowPrivilegeEscalation: false is rejected by the API when the
		// container is privileged or adds CAP_SYS_ADMIN, so skip it in those cases.
		switch {
		case sc.AllowPrivilegeEscalation != nil:
			changes = append(changes, Change{Container: ctr.Name, Field: "allowPrivilegeEscalation", Action: ActionKeep, Value: fmt.Sprint(*sc.AllowPrivilegeEscalation)})
		case sc.Privileged != nil && *sc.Privileged:
			changes = append(changes, Change{Container: ctr.Name, Field: "allowPrivilegeEscalation", Action: ActionSkip, Value: "container is privileged"})
		case addsSysAdmin(sc.Capabilities):
			changes = append(changes, Change{Container: ctr.Name, Field: "allowPrivilegeEscalation", Action: ActionSkip, Value: "container adds SYS_ADMIN"})
		default:
			sc.AllowPrivilegeEscalation = ptr.To(false)
			changes = append(changes, Change{Container: ctr.Name, Field: "allowPrivilegeEscalation", Action: ActionSet, Value: "false"})
		}

		// capabilities.drop: only set when nothing is dropped yet. Any
		// capabilities the user added are kept.
		if sc.Capabilities == nil {
			sc.Capabilities = &corev1.Capabilities{}
		}
		if len(sc.Capabilities.Drop) > 0 {
			changes = append(changes, Change{Container: ctr.Name, Field: "capabilities.drop", Action: ActionKeep, Value: fmt.Sprint(sc.Capabilities.Drop)})
		} else {
			sc.Capabilities.Drop = []corev1.Capability{"ALL"}
			changes = append(changes, Change{Container: ctr.Name, Field: "capabilities.drop", Action: ActionSet, Value: "[ALL]"})
		}

		// runAsNonRoot: a container inherits the pod-level value, so a value
		// set on the pod counts as set too and must not be overridden.
		switch {
		case sc.RunAsNonRoot != nil:
			changes = append(changes, Change{Container: ctr.Name, Field: "runAsNonRoot", Action: ActionKeep, Value: fmt.Sprint(*sc.RunAsNonRoot)})
		case pod.RunAsNonRoot != nil:
			changes = append(changes, Change{Container: ctr.Name, Field: "runAsNonRoot", Action: ActionKeep, Value: fmt.Sprintf("%t (from pod)", *pod.RunAsNonRoot)})
		default:
			sc.RunAsNonRoot = ptr.To(true)
			changes = append(changes, Change{Container: ctr.Name, Field: "runAsNonRoot", Action: ActionSet, Value: "true"})
		}

		// readOnlyRootFilesystem only exists at container level.
		if sc.ReadOnlyRootFilesystem != nil {
			changes = append(changes, Change{Container: ctr.Name, Field: "readOnlyRootFilesystem", Action: ActionKeep, Value: fmt.Sprint(*sc.ReadOnlyRootFilesystem)})
		} else {
			sc.ReadOnlyRootFilesystem = ptr.To(true)
			changes = append(changes, Change{Container: ctr.Name, Field: "readOnlyRootFilesystem", Action: ActionSet, Value: "true"})
		}
	}

	return changes
}

// defaultResources returns the requests/limits used when an entry doesn't set
// its own. No CPU limit on purpose: it throttles even when the node is idle.
func defaultResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse(DefaultCPURequest),
			corev1.ResourceMemory: resource.MustParse(DefaultMemoryRequest),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse(DefaultMemoryLimit),
		},
	}
}

// hardenResources fills unset requests and limits on every container.
// With override, existing values that differ from want are also replaced
func hardenResources(cs []corev1.Container, want corev1.ResourceRequirements, override bool) []Change {
	var changes []Change

	for i := range cs {
		ctr := &cs[i]

		// Writing to a nil map panics, so make sure both exist.
		if ctr.Resources.Requests == nil {
			ctr.Resources.Requests = corev1.ResourceList{}
		}
		if ctr.Resources.Limits == nil {
			ctr.Resources.Limits = corev1.ResourceList{}
		}

		// Requests first, so the limit check below sees requests we just set.
		// Map order is random, so iterate sorted names for a stable output.
		for _, name := range slices.Sorted(maps.Keys(want.Requests)) {
			field := "resources.requests." + string(name)
			q := want.Requests[name]
			existing, ok := ctr.Resources.Requests[name]
			// Keep when already set, unless overriding with a different value.
			if ok && (!override || existing.Cmp(q) == 0) {
				changes = append(changes, Change{Container: ctr.Name, Field: field, Action: ActionKeep, Value: existing.String()})
				continue
			}
			// The API rejects a request higher than the limit, so compare with
			// the limit the container will end up with: the config's one if it
			// will be set below, otherwise the existing one.
			limit, hasLimit := ctr.Resources.Limits[name]
			if l, ok := want.Limits[name]; ok && (!hasLimit || override) {
				limit, hasLimit = l, true
			}
			if hasLimit && q.Cmp(limit) > 0 {
				changes = append(changes, Change{Container: ctr.Name, Field: field, Action: ActionSkip, Value: fmt.Sprintf("request %s is above limit %s", q.String(), limit.String())})
				continue
			}
			ctr.Resources.Requests[name] = q
			changes = append(changes, Change{Container: ctr.Name, Field: field, Action: ActionSet, Value: setValue(q, existing, ok)})
		}

		for _, name := range slices.Sorted(maps.Keys(want.Limits)) {
			field := "resources.limits." + string(name)
			q := want.Limits[name]
			existing, ok := ctr.Resources.Limits[name]
			if ok && (!override || existing.Cmp(q) == 0) {
				changes = append(changes, Change{Container: ctr.Name, Field: field, Action: ActionKeep, Value: existing.String()})
				continue
			}
			// The API rejects a limit lower than the request.
			if req, ok := ctr.Resources.Requests[name]; ok && q.Cmp(req) < 0 {
				changes = append(changes, Change{Container: ctr.Name, Field: field, Action: ActionSkip, Value: fmt.Sprintf("request %s is above limit %s", req.String(), q.String())})
				continue
			}
			ctr.Resources.Limits[name] = q
			changes = append(changes, Change{Container: ctr.Name, Field: field, Action: ActionSet, Value: setValue(q, existing, ok)})
		}
	}

	return changes
}

// setValue formats a set quantity, with the replaced one if there was any.
func setValue(q, old resource.Quantity, replaced bool) string {
	if replaced {
		return fmt.Sprintf("%s (was %s)", q.String(), old.String())
	}
	return q.String()
}

// addsSysAdmin reports whether capabilities adds SYS_ADMIN. The API only rejects the
// "CAP_SYS_ADMIN" spelling, but runtimes accept both, so check both.
func addsSysAdmin(caps *corev1.Capabilities) bool {
	if caps == nil {
		return false
	}
	return slices.Contains(caps.Add, "CAP_SYS_ADMIN") || slices.Contains(caps.Add, "SYS_ADMIN")
}

// hasSet reports whether any change actually sets a field
func hasSet(changes []Change) bool {
	for _, ch := range changes {
		if ch.Action == ActionSet {
			return true
		}
	}
	return false
}
