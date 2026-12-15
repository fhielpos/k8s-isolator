package isolation

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/fhielpos/k8s-isolator/internal/protected"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// temporal, will be evaluated at a later point
var ErrExistingPolicy = errors.New("workload is already selected by a NetworkPolicy")

// isolate blocks all traffic between Workloads A and B
// by creating one NetworkPolicy per side in each namespace.
// If DryRun is enabled, the NetworkPolicies are just printed to stdout
func Isolate(ctx context.Context, c kubernetes.Interface, req Request, podCIDR string) (Result, error) {
	res := Result{Name: req.Name, DryRun: req.DryRun}

	// Check both sides before creating anything: all or nothing.
	for _, s := range []struct {
		side string
		w    Workload
	}{{"a", req.A}, {"b", req.B}} {
		if protected.IsNamespace(s.w.Namespace) {
			return res, fmt.Errorf("%w: %s is in %s", protected.ErrNamespace, s.side, s.w.Namespace)
		}

		existing, err := discoverNetworkPolicies(ctx, c, s.w)
		if err != nil {
			return res, fmt.Errorf("discover policies for %s: %w", s.side, err)
		}
		if len(existing) > 0 {
			return res, fmt.Errorf("%w: %s is selected by %s", ErrExistingPolicy, s.side, policyNames(existing))
		}
	}

	createOpts := metav1.CreateOptions{}
	if req.DryRun {
		createOpts.DryRun = []string{metav1.DryRunAll}
	}

	for _, netpol := range planIsolation(req, podCIDR) {
		created, err := c.NetworkingV1().NetworkPolicies(netpol.Namespace).Create(ctx, netpol, createOpts)
		if apierrors.IsAlreadyExists(err) {
			continue
		}
		if err != nil {
			return res, fmt.Errorf("creating NetworkPolicy %s/%s: %w", netpol.Namespace, netpol.Name, err)
		}
		res.Changes = append(res.Changes, Change{
			Action:    ActionCreate,
			Namespace: created.Namespace,
			Name:      created.Name,
			Policy:    created,
		})
	}
	return res, nil
}

// policyNames formats the NetworkPolicy names as "namespace/name" for error messages
// temporal, will go away in a future feature
func policyNames(pols []networkingv1.NetworkPolicy) string {
	names := make([]string, len(pols))
	for i, p := range pols {
		names[i] = p.Namespace + "/" + p.Name
	}
	return strings.Join(names, ", ")
}

// planIsolation returns the resulting NetworkPolicies after comparing any
// already existing ones
// TODO: check already existing NetworkPolicies
func planIsolation(req Request, podCIDR string) []*networkingv1.NetworkPolicy {
	return []*networkingv1.NetworkPolicy{
		newNetworkPolicy(req.Name, "a", req.A, req.B, podCIDR),
		newNetworkPolicy(req.Name, "b", req.B, req.A, podCIDR),
	}
}

// newNetworkPolicy returns a NetworkPolicy where every target is allowed except
// the pods from `target`
// If podCIDR is set, traffic to and from outside the cluster is allowed too.
func newNetworkPolicy(name, side string, source, target Workload, podCIDR string) *networkingv1.NetworkPolicy {
	peers := peersExcept(target)
	if podCIDR != "" {
		peers = append(peers, externalPeer(podCIDR))
	}

	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      NamePrefix + name + "-" + side,
			Namespace: source.Namespace,
			Labels: map[string]string{
				ManagedByLabel:   ManagedByLabelValue,
				IsolationIDLabel: name,
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: source.Selector},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: peers}},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{To: peers}},
		},
	}
}

// peersExcept returns NetworkPolicy peers that match every pod
// except the pods from `target`
// this function was scaffolded with AI for time saving
func peersExcept(target Workload) []networkingv1.NetworkPolicyPeer {
	peers := []networkingv1.NetworkPolicyPeer{
		// Pods in every namespace except the target's.
		{
			NamespaceSelector: &metav1.LabelSelector{
				MatchExpressions: []metav1.LabelSelectorRequirement{{
					Key:      corev1.LabelMetadataName, // "kubernetes.io/metadata.name"
					Operator: metav1.LabelSelectorOpNotIn,
					Values:   []string{target.Namespace},
				}},
			},
		},
	}

	// Pods in the target's namespace that are not the target.
	// One peer per key; peers are OR'ed, so a pod is allowed if ANY of
	// the target's labels doesn't match. Sorted so the output is stable.
	keys := make([]string, 0, len(target.Selector))
	for k := range target.Selector {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		peers = append(peers, networkingv1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{corev1.LabelMetadataName: target.Namespace},
			},
			PodSelector: &metav1.LabelSelector{
				MatchExpressions: []metav1.LabelSelectorRequirement{{
					Key:      k,
					Operator: metav1.LabelSelectorOpNotIn,
					Values:   []string{target.Selector[k]},
				}},
			},
		})
	}
	return peers
}

// externalPeer returns a peer that matches every IP outside the pod network, such
// as the internet, nodes and load balancers. The pod network is excluded because
// some CNIs also match pod IPs with ipBlock, which would let the target back in.
func externalPeer(podCIDR string) networkingv1.NetworkPolicyPeer {
	all := "0.0.0.0/0"
	if strings.Contains(podCIDR, ":") {
		all = "::/0"
	}
	return networkingv1.NetworkPolicyPeer{
		IPBlock: &networkingv1.IPBlock{CIDR: all, Except: []string{podCIDR}},
	}
}

// Prune deletes the NetworkPolicies managed by the controller that no Request in
// reqs would create. NetworkPolicies without the managed-by label are never touched.
func Prune(ctx context.Context, c kubernetes.Interface, reqs []Request) (Result, error) {
	var errs []error
	res := Result{}
	keep := make(map[types.NamespacedName]struct{})

	// Plan for all isolations so we know what to keep
	for _, req := range reqs {
		for _, np := range planIsolation(req, "") {
			keep[types.NamespacedName{Namespace: np.Namespace, Name: np.Name}] = struct{}{}
		}
	}

	// Get current NetworkPolicies managed by the controller
	netpols, err := c.NetworkingV1().NetworkPolicies(metav1.NamespaceAll).List(ctx, metav1.ListOptions{
		LabelSelector: ManagedByLabel + "=" + ManagedByLabelValue})
	if err != nil {
		return res, fmt.Errorf("listing managed NetworkPolicies: %w", err)
	}

	// Check every NetworkPolicy and compare it with our keep list
	for _, np := range netpols.Items {
		key := types.NamespacedName{Namespace: np.Namespace, Name: np.Name}

		if _, exists := keep[key]; !exists {
			// NetworkPolicy is no longer in the config, prune it
			err := c.NetworkingV1().NetworkPolicies(np.Namespace).Delete(ctx, np.Name, metav1.DeleteOptions{})
			if apierrors.IsNotFound(err) {
				// NetworkPolicy has already been deleted, skip reporting it
				continue
			}
			if err != nil {
				// Don't exit, continue with the rest
				errs = append(errs, fmt.Errorf("deleting NetworkPolicy %s: %w", key, err))
				continue
			}

			res.Changes = append(res.Changes, Change{Action: ActionDelete, Namespace: np.Namespace, Name: np.Name})
		}
	}

	return res, errors.Join(errs...)
}
