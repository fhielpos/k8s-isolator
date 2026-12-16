package hardening

import (
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestHarden(t *testing.T) {

	const (
		namespace = "shop"
		name      = "web"
		container = "app"
	)

	var (
		target = Target{Namespace: namespace, Kind: "Deployment", Name: name}

		// A container with every hardened field already set, to a weaker value.
		fullySet = corev1.Container{
			Name: container,
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: ptr.To(true),
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"NET_RAW"}},
				RunAsNonRoot:             ptr.To(false),
				ReadOnlyRootFilesystem:   ptr.To(false),
			},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("10m"),
					corev1.ResourceMemory: resource.MustParse("16Mi"),
				},
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("32Mi"),
				},
			},
		}
		unconfined = &corev1.PodSecurityContext{
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined},
		}
	)

	tests := []struct {
		name        string
		existing    []runtime.Object
		req         Request
		wantErr     bool
		wantActions map[string]Action // key: "<container>.<field>", or "pod.<field>"
		wantUpdate  bool
	}{
		{
			name:     "unset fields are all set",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{Name: container})},
			req:      Request{Name: "harden-web", Target: target},
			wantActions: map[string]Action{
				"pod.seccompProfile":            ActionSet,
				"app.allowPrivilegeEscalation":  ActionSet,
				"app.capabilities.drop":         ActionSet,
				"app.runAsNonRoot":              ActionSet,
				"app.readOnlyRootFilesystem":    ActionSet,
				"app.resources.requests.cpu":    ActionSet,
				"app.resources.requests.memory": ActionSet,
				"app.resources.limits.memory":   ActionSet,
			},
			wantUpdate: true,
		},
		{
			name:     "already set fields are kept and nothing is updated",
			existing: []runtime.Object{newDeployment(namespace, name, unconfined, fullySet)},
			req:      Request{Name: "harden-web", Target: target},
			wantActions: map[string]Action{
				"pod.seccompProfile":            ActionKeep,
				"app.allowPrivilegeEscalation":  ActionKeep,
				"app.capabilities.drop":         ActionKeep,
				"app.runAsNonRoot":              ActionKeep,
				"app.readOnlyRootFilesystem":    ActionKeep,
				"app.resources.requests.cpu":    ActionKeep,
				"app.resources.requests.memory": ActionKeep,
				"app.resources.limits.memory":   ActionKeep,
			},
			wantUpdate: false,
		},
		{
			name: "privileged container skips allowPrivilegeEscalation",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{
				Name:            container,
				SecurityContext: &corev1.SecurityContext{Privileged: ptr.To(true)},
			})},
			req: Request{Name: "harden-web", Target: target},
			wantActions: map[string]Action{
				"app.allowPrivilegeEscalation": ActionSkip,
			},
			wantUpdate: true,
		},
		{
			name: "container adding SYS_ADMIN skips allowPrivilegeEscalation",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{
				Name: container,
				SecurityContext: &corev1.SecurityContext{
					Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"SYS_ADMIN"}},
				},
			})},
			req: Request{Name: "harden-web", Target: target},
			wantActions: map[string]Action{
				"app.allowPrivilegeEscalation": ActionSkip,
				"app.capabilities.drop":        ActionSet,
			},
			wantUpdate: true,
		},
		{
			// The container inherits runAsNonRoot from the pod, so setting it
			// on the container would override the user's explicit choice.
			name: "runAsNonRoot set on the pod is not overridden on the container",
			existing: []runtime.Object{newDeployment(namespace, name,
				&corev1.PodSecurityContext{RunAsNonRoot: ptr.To(false)},
				corev1.Container{Name: container},
			)},
			req: Request{Name: "harden-web", Target: target},
			wantActions: map[string]Action{
				"app.runAsNonRoot": ActionKeep,
			},
			wantUpdate: true,
		},
		{
			name: "memory request above the default limit skips the limit",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{
				Name: container,
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
				},
			})},
			req: Request{Name: "harden-web", Target: target},
			wantActions: map[string]Action{
				"app.resources.requests.memory": ActionKeep,
				"app.resources.limits.memory":   ActionSkip,
			},
			wantUpdate: true,
		},
		{
			name:     "resources set in the config override different existing values",
			existing: []runtime.Object{newDeployment(namespace, name, unconfined, fullySet)},
			req: Request{Name: "harden-web", Target: target, Resources: &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("16Mi")},
				Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")},
			}},
			wantActions: map[string]Action{
				"app.resources.requests.memory": ActionKeep, // equal value
				"app.resources.limits.memory":   ActionSet,  // 32Mi -> 64Mi
			},
			wantUpdate: true,
		},
		{
			// Setting 100m with a 50m limit would make the API reject the Update.
			name: "config request above the existing limit skips the request",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{
				Name: container,
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("5m")},
					Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m")},
				},
			})},
			req: Request{Name: "harden-web", Target: target, Resources: &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
			}},
			wantActions: map[string]Action{
				"app.resources.requests.cpu": ActionSkip,
			},
			wantUpdate: true,
		},
		{
			name: "config request above the existing limit is set when the config raises the limit",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{
				Name: container,
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("5m")},
					Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m")},
				},
			})},
			req: Request{Name: "harden-web", Target: target, Resources: &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
				Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m")},
			}},
			wantActions: map[string]Action{
				"app.resources.requests.cpu": ActionSet,
				"app.resources.limits.cpu":   ActionSet,
			},
			wantUpdate: true,
		},
		{
			name:     "dry run sends the update with DryRun",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{Name: container})},
			req:      Request{Name: "harden-web", DryRun: true, Target: target},
			wantActions: map[string]Action{
				"app.runAsNonRoot": ActionSet,
			},
			wantUpdate: true,
		},
		{
			name:     "unsupported kind returns an error",
			existing: []runtime.Object{newDeployment(namespace, name, nil, corev1.Container{Name: container})},
			req:      Request{Name: "harden-web", Target: Target{Namespace: namespace, Kind: "StatefulSet", Name: name}},
			wantErr:  true,
		},
		{
			name:     "Deployment in a protected namespace is refused",
			existing: []runtime.Object{newDeployment("kube-system", name, nil, corev1.Container{Name: container})},
			req:      Request{Name: "harden-web", Target: Target{Namespace: "kube-system", Kind: "Deployment", Name: name}},
			wantErr:  true,
		},
		{
			name:    "missing Deployment returns an error",
			req:     Request{Name: "harden-web", Target: target},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientset(tc.existing...)

			res, err := Harden(t.Context(), c, tc.req)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Harden() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Harden() error = %v", err)
			}

			got := map[string]Action{}
			for _, ch := range res.Changes {
				got[changeKey(ch)] = ch.Action
			}
			for key, want := range tc.wantActions {
				if got[key] != want {
					t.Errorf("%s: action = %q, want %q", key, got[key], want)
				}
			}

			// The fake clientset ignores DryRun and saves the object anyway,
			// so check the Update call itself instead of the stored object.
			updates := updateActions(c)
			if tc.wantUpdate != (len(updates) == 1) {
				t.Fatalf("got %d Update calls, want update = %v", len(updates), tc.wantUpdate)
			}
			if tc.wantUpdate {
				gotDryRun := slices.Contains(updates[0].UpdateOptions.DryRun, metav1.DryRunAll)
				if gotDryRun != tc.req.DryRun {
					t.Errorf("Update DryRun = %v, want %v", gotDryRun, tc.req.DryRun)
				}
			}
		})
	}

}

func newDeployment(namespace, name string, pod *corev1.PodSecurityContext, containers ...corev1.Container) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					SecurityContext: pod,
					Containers:      containers,
				},
			},
		},
	}
}

// changeKey identifies a change as "<container>.<field>", or "pod.<field>"
// for pod-level fields.
func changeKey(ch Change) string {
	if ch.Container == "" {
		return "pod." + ch.Field
	}
	return ch.Container + "." + ch.Field
}

// updateActions returns the Update calls the fake clientset received.
func updateActions(c *fake.Clientset) []clienttesting.UpdateActionImpl {
	var updates []clienttesting.UpdateActionImpl
	for _, a := range c.Actions() {
		if u, ok := a.(clienttesting.UpdateActionImpl); ok {
			updates = append(updates, u)
		}
	}
	return updates
}
