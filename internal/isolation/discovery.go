package isolation

import (
	"context"
	"fmt"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	"k8s.io/client-go/kubernetes"
)

// discoverNetworkPolicies returns the NetworkPolicies in w.Namespace
// that select pods from our workload
func discoverNetworkPolicies(ctx context.Context, c kubernetes.Interface, w Workload) ([]networkingv1.NetworkPolicy, error) {

	var netpols []networkingv1.NetworkPolicy

	// list all network policies in namespace
	npols, err := c.NetworkingV1().NetworkPolicies(w.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing networkpolicies in %s: %w", w.Namespace, err)
	}

	if len(npols.Items) == 0 {
		// no netpols are present in the namespace, skip
		return nil, nil
	}

	// look for the pods that match our selector
	pods, err := c.CoreV1().Pods(w.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(w.Selector).String(),
	})
	if err != nil {
		return nil, fmt.Errorf("listing pods in %s: %w", w.Namespace, err)
	}

	var podLabels []labels.Set
	for _, pod := range pods.Items {
		podLabels = append(podLabels, labels.Set(pod.Labels))
	}
	if len(podLabels) == 0 {
		podLabels = append(podLabels, labels.Set(w.Selector))
	}

	// check if any networkpolicy targets our workload
	for _, np := range npols.Items {
		// exclude the policies that are managed by this operator
		if np.Labels[ManagedByLabel] == ManagedByLabelValue {
			continue
		}

		selector, err := metav1.LabelSelectorAsSelector(&np.Spec.PodSelector)
		if err != nil {
			return nil, fmt.Errorf("NetworkPolicy %s/%s has an invalid podSelector: %w", np.Namespace, np.Name, err)
		}

		for _, label := range podLabels {
			if selector.Matches(label) {
				netpols = append(netpols, np)
				// a single match is enough
				break
			}
		}
	}

	return netpols, nil
}
