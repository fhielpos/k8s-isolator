CLUSTER ?= tyk-demo
CONTEXT := kind-$(CLUSTER)
RELEASE ?= k8s-isolator
NAMESPACE ?= k8s-isolator

.PHONY: all setup-kind setup-workloads install-k8s-isolator teardown

all: setup-kind setup-workloads install-k8s-isolator

setup-kind:
	kind create cluster --name $(CLUSTER)

setup-workloads:
	kubectl --context $(CONTEXT) apply -f demo/manifests/
	kubectl --context $(CONTEXT) wait --for=condition=Available deploy --all -A --timeout=120s

install-k8s-isolator:
	helm --kube-context $(CONTEXT) upgrade --install $(RELEASE) deploy/helm -n $(NAMESPACE) --create-namespace -f demo/values.yaml
	kubectl --context $(CONTEXT) -n $(NAMESPACE) rollout status deploy/$(RELEASE) --timeout=120s

teardown:
	kind delete cluster --name $(CLUSTER)
