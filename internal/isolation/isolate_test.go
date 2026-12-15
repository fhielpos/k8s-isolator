package isolation

import (
	"errors"
	"maps"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/fhielpos/k8s-isolator/internal/protected"
)

func TestPeersExcept(t *testing.T) {
	tests := []struct {
		name      string
		target    Workload
		namespace string
		podLabels map[string]string
		want      bool
	}{
		{
			name:      "target pod is blocked",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "web"}},
			namespace: "default",
			podLabels: map[string]string{"app": "web"},
			want:      false,
		},
		{
			name:      "target pod with extra labels is blocked",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "web"}},
			namespace: "default",
			podLabels: map[string]string{"app": "web", "foo": "bar"},
			want:      false,
		},
		{
			name:      "target pod with multiple labels is blocked",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "web", "role": "control-plane", "version": "v2"}},
			namespace: "default",
			podLabels: map[string]string{"app": "web", "role": "control-plane", "version": "v2"},
			want:      false,
		},
		{
			name:      "pod with partial match is allowed",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "web", "role": "control-plane", "version": "v2"}},
			namespace: "default",
			podLabels: map[string]string{"app": "web", "role": "worker", "version": "v2"},
			want:      true,
		},
		{
			name:      "other pod in target namespace is allowed",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "web"}},
			namespace: "default",
			podLabels: map[string]string{"app": "shop"},
			want:      true,
		},
		{
			name:      "pod without labels is allowed",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "web"}},
			namespace: "default",
			podLabels: map[string]string{},
			want:      true,
		},
		{
			name:      "pod with matching selector in another namespace is allowed",
			target:    Workload{Namespace: "default", Selector: map[string]string{"app": "api"}},
			namespace: "shop",
			podLabels: map[string]string{"app": "api"},
			want:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			peers := peersExcept(tc.target)
			got := matchesAnyPeers(t, peers, tc.namespace, tc.podLabels)
			if got != tc.want {
				t.Errorf("pod %v in %q: allowed = %v, want %v", tc.podLabels, tc.namespace, got, tc.want)
			}
		})
	}
}

// matchesAnyPeers reports if a pod is allowed by the peers
func matchesAnyPeers(t *testing.T, peers []networkingv1.NetworkPolicyPeer, namespace string, podLabels map[string]string) bool {
	t.Helper()

	nsLabels := labels.Set{corev1.LabelMetadataName: namespace}
	for _, p := range peers {
		if p.NamespaceSelector == nil {
			// peersExcept always sets NamespaceSelector
			t.Fatalf("peer doesn't have NamespaceSelector set: %+v", p)
		}
		if selectorMatches(t, p.NamespaceSelector, nsLabels) && selectorMatches(t, p.PodSelector, labels.Set(podLabels)) {
			return true
		}
	}
	return false
}

// selectorMatches checks wether a selector matches our probe
func selectorMatches(t *testing.T, s *metav1.LabelSelector, set labels.Set) bool {
	t.Helper()

	// no selector means match everything in a peer; LabelSelectorAsSelector would return the opposite
	if s == nil {
		return true
	}
	sel, err := metav1.LabelSelectorAsSelector(s)
	if err != nil {
		t.Fatalf("invalid selector %+v: %v", s, err)
	}

	return sel.Matches(set)
}

func TestNewNetworkPolicy(t *testing.T) {
	source := Workload{Namespace: "default", Selector: map[string]string{"app": "gateway"}}
	target := Workload{Namespace: "shop", Selector: map[string]string{"app": "api"}}
	const name = "incident-123"

	np := newNetworkPolicy(name, "a", source, target)

	if np.Name != NamePrefix+name+"-a" {
		t.Errorf("invalid NetworkPolicy name: %q, want: %q", np.Name, NamePrefix+name+"-a")
	}
	if np.Namespace != source.Namespace {
		t.Errorf("invalid NetworkPolicy namespace: %q, want: %q", np.Namespace, source.Namespace)
	}
	if np.Labels[ManagedByLabel] != ManagedByLabelValue {
		t.Errorf("invalid managed-by label: %q, want: %q", np.Labels[ManagedByLabel], ManagedByLabelValue)
	}
	if np.Labels[IsolationIDLabel] != name {
		t.Errorf("invalid isolation ID label: %q, want: %q", np.Labels[IsolationIDLabel], name)
	}
	if !maps.Equal(np.Spec.PodSelector.MatchLabels, source.Selector) {
		t.Errorf("invalid podSelector: %v, want: %v", np.Spec.PodSelector.MatchLabels, source.Selector)
	}

}

func TestPrune(t *testing.T) {

	const (
		removedIncidentName          = "incident-123"
		keptIncidentName             = "incident-345"
		defaultNamespace             = "default"
		shopNamespace                = "shop"
		apiNamespace                 = "api"
		userCreatedNetworkPolicyName = "my-custom-networkpolicy"
	)

	var (
		managedLabel       = map[string]string{ManagedByLabel: ManagedByLabelValue}
		defaultAPIWorkload = Workload{Namespace: defaultNamespace, Selector: map[string]string{"app": "api"}}
		apiGatewayWorkload = Workload{Namespace: apiNamespace, Selector: map[string]string{"app": "gateway"}}
	)

	tests := []struct {
		name        string
		existing    []runtime.Object
		reqs        []Request
		wantDeleted []types.NamespacedName
		wantKept    []types.NamespacedName
	}{
		{
			name: "existing user created NetworkPolicy is kept while removed entry is deleted",
			existing: []runtime.Object{
				createNetworkPolicy(defaultNamespace, NamePrefix+removedIncidentName+"-a", managedLabel),
				createNetworkPolicy(defaultNamespace, userCreatedNetworkPolicyName, nil),
				createNetworkPolicy(apiNamespace, NamePrefix+keptIncidentName+"-b", managedLabel),
			},
			reqs: []Request{{
				Name: keptIncidentName,
				A:    defaultAPIWorkload,
				B:    apiGatewayWorkload,
			}},
			wantDeleted: []types.NamespacedName{
				{
					Namespace: defaultNamespace,
					Name:      NamePrefix + removedIncidentName + "-a",
				}},
			wantKept: []types.NamespacedName{
				{
					Namespace: apiNamespace,
					Name:      NamePrefix + keptIncidentName + "-b",
				},
				{
					Namespace: defaultNamespace,
					Name:      userCreatedNetworkPolicyName,
				}},
		},
		{
			name: "empty config deletes every managed NetworkPolicy and keeps user created ones",
			existing: []runtime.Object{
				createNetworkPolicy(defaultNamespace, NamePrefix+keptIncidentName+"-a", managedLabel),
				createNetworkPolicy(apiNamespace, NamePrefix+keptIncidentName+"-b", managedLabel),
				createNetworkPolicy(defaultNamespace, userCreatedNetworkPolicyName, nil),
			},
			reqs: nil,
			wantDeleted: []types.NamespacedName{
				{
					Namespace: defaultNamespace,
					Name:      NamePrefix + keptIncidentName + "-a",
				},
				{
					Namespace: apiNamespace,
					Name:      NamePrefix + keptIncidentName + "-b",
				}},
			wantKept: []types.NamespacedName{
				{
					Namespace: defaultNamespace,
					Name:      userCreatedNetworkPolicyName,
				}},
		},
		{
			// Same entry name, but B moved from shop to api: the policy left in shop must go.
			name: "entry moved to another namespace deletes the old NetworkPolicy",
			existing: []runtime.Object{
				createNetworkPolicy(defaultNamespace, NamePrefix+keptIncidentName+"-a", managedLabel),
				createNetworkPolicy(shopNamespace, NamePrefix+keptIncidentName+"-b", managedLabel),
			},
			reqs: []Request{{
				Name: keptIncidentName,
				A:    defaultAPIWorkload,
				B:    apiGatewayWorkload,
			}},
			wantDeleted: []types.NamespacedName{
				{
					Namespace: shopNamespace,
					Name:      NamePrefix + keptIncidentName + "-b",
				}},
			wantKept: []types.NamespacedName{
				{
					Namespace: defaultNamespace,
					Name:      NamePrefix + keptIncidentName + "-a",
				}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientset(tc.existing...)

			if _, err := Prune(t.Context(), c, tc.reqs); err != nil {
				t.Fatalf("Prune() error = %v", err)
			}

			for _, nn := range tc.wantKept {
				_, err := c.NetworkingV1().NetworkPolicies(nn.Namespace).Get(t.Context(), nn.Name, metav1.GetOptions{})
				if err != nil {
					t.Errorf("%s: want kept, got error: %v", nn, err)
				}
			}
			for _, nn := range tc.wantDeleted {
				_, err := c.NetworkingV1().NetworkPolicies(nn.Namespace).Get(t.Context(), nn.Name, metav1.GetOptions{})
				if !apierrors.IsNotFound(err) {
					t.Errorf("%s: want deleted, got error: %v", nn, err)
				}
			}
		})
	}

}

func TestIsolate(t *testing.T) {
	app := Workload{Namespace: "default", Selector: map[string]string{"app": "api"}}
	dns := Workload{Namespace: "kube-system", Selector: map[string]string{"k8s-app": "kube-dns"}}

	tests := []struct {
		name string
		req  Request
	}{
		{
			name: "workload a in a protected namespace is refused",
			req:  Request{Name: "incident-123", A: dns, B: app},
		},
		{
			// Side b would get its own NetworkPolicy in kube-system and could cut DNS
			name: "workload b in a protected namespace is refused",
			req:  Request{Name: "incident-123", A: app, B: dns},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientset()

			_, err := Isolate(t.Context(), c, tc.req)
			if !errors.Is(err, protected.ErrNamespace) {
				t.Fatalf("Isolate() error = %v, want %v", err, protected.ErrNamespace)
			}

			for _, a := range c.Actions() {
				if a.GetVerb() == "create" {
					t.Errorf("unexpected create of %s in %s", a.GetResource().Resource, a.GetNamespace())
				}
			}
		})
	}
}

func createNetworkPolicy(namespace, name string, lbls map[string]string) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    lbls,
		},
	}
}
