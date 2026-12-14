# k8s-isolator

## What this tool does

`k8s-isolator` is a small Kubernetes tool that lets you isolate two workloads while keeping other networking capabilities by creating NetworkPolicies. It also allows user to harden Deployments by adding missing `securityContext` fields to both Pod and Containers, as well as adding missing `Requests` and `Limits`.

**Notes:** Modifiying the `securityContext` of a Deployment pod template spec involves rotating pods and some fields, such as `runAsNonRoot` or `readOnlyFileSystem` can prevent new pods from starting.

## Starting point

I will try to keep this as basic as possible and only use `client-go` instead of `kubebuilder` or other frameworks.

Will use Kind with the default CNI, meaning I will mostly focus on using the vanilla NetworkPolicies. This brings some limitations since NetworkPolicies can only `Allow` traffic and not directly `Deny` it.

## Design

### Decisions

* Workloads will be defined in a config file, following a declarative approach. Controllers then will reconcile actual status and apply the desired state.
* Already set `securityContext` fields won't be overwritten, we will let users keep their current settings. These are reported as `keep`.
* Isolation targets workloads by label, to restrict traffic between services, but hardening needs a specific Deployment since it modifies the target and restarts its pods.

### Isolator

Isolator will first check both of the affected namespaces and look for NetworkPolicies, if there aren't any, we will create the necessary isolating NetworkPolicies.

In a next feature, we will look for already existing policies and patch them, only if an `Enforce` flag is set. This is a dangerous feature since the policies could be owned by an external resource such as a Helm release or Flux / Argo.

**Limitations**:
* The current approach also blocks traffic leaving or entering the cluster, such as egress to the internet and ingress from nodes or load balancers.

### Hardener

Hardener will iterate over a Deployment's pod template and container `securityContext`, setting the fields that are not explicitly set to hardened defaults: `seccompProfile`, `allowPrivilegeEscalation`, `capabilities.drop`, `runAsNonRoot` and `readOnlyRootFilesystem`. It will also update the Pod's `Requests` and `Limits` if they are not set or they don't match the values set by the config.

**Limitations**:
* Patching the Deployment pod template spec will rotate pods.
* Some `securityContext` fields can prevent new pods from starting.

## Deploy

### Kind setup

```bash
# Create cluster
kind create cluster --name tyk
# Apply test workloads
kubectl apply -f manifests/
```

TODO: Dockerfile

TODO: Helm chart

## Usage

### Config

The operator reads a config file with the following format:

```yaml
isolate:
  - name: isolation-name
    dryRun: true # The API server validates the NetworkPolicies without saving them, and the result is printed
    a:
      namespace: workload-a-namespace
      selector:
        app: foo
    b:
      namespace: workload-b-namespace
      selector:
        app: bar
harden:
  - name: shop
    dryRun: true # The controller will only print the changes to the Deployment instead of applying
    target:
      name: shop-deployment
      kind: Deployment
      namespace: shop
    resources:
        requests: {cpu: 50m, memory: 64Mi}  # Controller defaults
        limits: {memory: 128Mi}             # Controller defaults
```

### Run

```bash
go run ./cmd/isolator -f config.yaml
```
