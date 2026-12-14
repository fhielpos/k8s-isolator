# k8s-isolator

## What this controller does

`k8s-isolator` is a small Kubernetes controller that lets you isolate two workloads while keeping other networking capabilities by creating NetworkPolicies. It also allows users to harden Deployments by adding missing `securityContext` fields to both the pod and its containers, as well as adding missing `requests` and `limits`.

**Note:** Modifying the `securityContext` of a Deployment's pod template rotates its pods, and some fields, such as `runAsNonRoot` or `readOnlyRootFilesystem`, can prevent new pods from starting.

## Starting point

I will try to keep this as basic as possible and only use `client-go` instead of `kubebuilder` or other frameworks.

I will use kind with the default CNI, meaning I will mostly focus on using the vanilla NetworkPolicies. This brings some limitations since NetworkPolicies can only `Allow` traffic and not directly `Deny` it.

## Design

### Decisions

* Workloads will be defined in a config file, following a declarative approach. The controller will then reconcile the actual state and apply the desired state.
* Already set `securityContext` fields won't be overwritten; users keep their current settings. These are reported as `keep`.
* `Resources` that have been already set by a user can be overwritten by specifying it in the config.
* Isolation targets workloads by label, to restrict traffic between services, but hardening needs a specific Deployment since it modifies the target and restarts its pods.

### Isolator

Isolator will first check both of the affected namespaces and look for NetworkPolicies not managed by the controller that target the configured workloads. If there aren't any, it will create the necessary isolating NetworkPolicies in both namespaces.

NetworkPolicies are created first; then Prune deletes every controller-managed policy that is no longer part of the config.

In a next feature, we will look for already existing policies and patch them, only if an `Enforce` flag is set. This is a dangerous feature since the policies could be owned by an external resource such as a Helm release or Flux / Argo.

**Limitations**:
* The current approach also blocks traffic leaving or entering the cluster, such as egress to the internet and ingress from nodes or load balancers.
* Prune has no `dryRun` mode: removing an entry from the config deletes its policies on the next run.
* Two entries selecting the same pods combine as a union, since NetworkPolicies are additive: each one allows the peer the other blocks. Isolation still holds through the peer side policy, but only as long as both sides are enforced.
* Editing an entry selector while keeping its name and namespaces doesn't update the existing NetworkPolicy, since `Create` returns `AlreadyExists`.

### Hardener

Hardener will iterate over a Deployment's pod template and container `securityContext`, setting the fields that are not explicitly set to hardened defaults: `seccompProfile`, `allowPrivilegeEscalation`, `capabilities.drop`, `runAsNonRoot` and `readOnlyRootFilesystem`. It will also update the containers' `requests` and `limits` if they are not set, or if they don't match the values set in the config.

Values that will be applied for `securityContext`:

| Field | Value | Except |
|---|---|---|
| `seccompProfile.type` | `RuntimeDefault` | Already set |
| `allowPrivilegeEscalation` | `false` | Already set OR the container has `privileged: true` OR capabilities add `SYS_ADMIN` or `CAP_SYS_ADMIN` |
| `capabilities.drop` | `ALL` | Something is already dropped |
| `runAsNonRoot` | `true` | Already set on the container or the pod |
| `readOnlyRootFilesystem` | `true` | Already set |

Values that will be applied for `resources`:

**Defaults:**

| Field | Value | Except |
|---|---|---|
| `requests.cpu` | `50m` | Already set |
| `requests.memory` | `64Mi` | Already set |
| `limits.memory` | `128Mi` | Already set OR the existing request is higher than `128Mi`, since the API rejects a request higher than the limit |
| `limits.cpu` | Not set | CPU limits can cause throttling, so it has been excluded |

**Limitations**:
* Only Deployments are currently supported.
* Patching the Deployment pod template spec will rotate pods.
* Some `securityContext` fields can prevent new pods from starting.
* CPU limits are not set since it can cause latency because of CPU throttling.
* Default values may not be suitable for all workloads.

#### Undo

Undo isn't developed yet, but the idea is the following: the current state is stored inside a `previous-state` annotation. This annotation is then used by the controller to revert the changes it has done. The implementation is similar to Harden: iterate over the previous state and apply those values instead.

The annotation will be written before `Update` is called, and only if it doesn't exist already, so running Harden again doesn't overwrite the original state.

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

The controller reads a config file with the following format:

```yaml
isolate:
  - name: isolation-name
    dryRun: true # The API server validates the NetworkPolicies without saving them, and the result is printed. Has no effect when deleting an entry.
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
    dryRun: true # The API server validates the changes without saving them, and the result is printed
    target:
      name: shop-deployment
      kind: Deployment
      namespace: shop
    resources:
      requests: {cpu: 100m, memory: 128Mi}  # Overrides the controller's defaults
      limits: {memory: 256Mi}
```

### Run

```bash
go run ./cmd/isolator -f config.yaml
```

## Tests

```bash
go test ./... -v
```
