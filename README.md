# k8s-isolator

## What this controller does

`k8s-isolator` is a small Kubernetes controller that lets you isolate two workloads while keeping other networking capabilities by creating NetworkPolicies. It also allows users to harden Deployments by adding missing `securityContext` fields to both the pod and its containers, as well as adding missing `requests` and `limits`.

The following list of namespaces can't be modified by this controller: `kube-system`, `kube-public` and `kube-node-lease`. Modifying workloads or restricting networking in these namespaces can break the whole cluster.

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
* Isolated workloads keep traffic to and from outside the cluster (internet, nodes, load balancers) when the pod CIDR is set: an `ipBlock` peer allows `0.0.0.0/0` except the pod CIDR. The pod network is excluded because some CNIs also match pod IPs with `ipBlock`, which would let the isolated peer back in. Without it, that traffic is blocked too.

**Limitations**:
* Logs are noisy: they are the only way to display `dryRun` results, and every result is printed again on each reconcile interval.

### Isolator

Isolator will first check both of the affected namespaces and look for NetworkPolicies not managed by the controller that target the configured workloads. If there aren't any, it will create the necessary isolating NetworkPolicies in both namespaces.

NetworkPolicies are created first; then Prune deletes every controller-managed policy that is no longer part of the config.

In a next feature, we will look for already existing policies and patch them, only if an `Enforce` flag is set. This is a dangerous feature since the policies could be owned by an external resource such as a Helm release or Flux / Argo.

**Limitations**:
* Prune has no `dryRun` mode: removing an entry from the config deletes its policies on the next run.
* Two entries selecting the same pods combine as a union, since NetworkPolicies are additive: each one allows the peer the other blocks. Isolation still holds through the peer side policy, but only as long as both sides are enforced.
* NetworkPolicies target Pods by their labels, an unlabeled pod would continue to have traffic allowed.
* Editing an entry selector while keeping its name and namespaces doesn't update the existing NetworkPolicy, since `Create` returns `AlreadyExists`.
* The pod CIDR used in the `ipBlock` is never verified against the cluster inside the controller, so it could be wrongly set by a user. If it's wrong or too narrow, pods outside it fall under the `ipBlock` peer, and on CNIs that match pod IPs with `ipBlock` the isolated peer gets through.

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
* Updating the Deployment pod template rotates its pods.
* Some `securityContext` fields can prevent new pods from starting.
* CPU limits are not set since it can cause latency because of CPU throttling.
* Default values may not be suitable for all workloads.

#### Undo

Undo isn't developed yet, but the idea is the following: the current state is stored inside a `previous-state` annotation. This annotation is then used by the controller to revert the changes it has done. The implementation is similar to Harden: iterate over the previous state and apply those values instead.

The annotation will be written before `Update` is called, and only if it doesn't exist already, so running Harden again doesn't overwrite the original state.

## Deploy

### Prerequisites

- `Kind`
- `Docker`
- `Kubectl`
- `Helm`
- `Make`
- `Golang 1.27` (only to run `go test ./...` or build the binary yourself)

### Quick start on kind

```bash
# Creates a kind cluster, deploys the demo workloads and installs the controller
make all
```

See [Demo](#demo) for what to do next, and `make teardown` to delete the cluster.

### Image

Every merge to `main` builds and pushes a multi-arch image (`linux/amd64`, `linux/arm64`) to `ghcr.io/fhielpos/k8s-isolator`, tagged `latest` and `sha-<commit>`. The image is distroless, static and runs as a non-root numeric user (`65532`).

To build and use a local image instead:

```bash
docker build -t k8s-isolator:dev .
kind load docker-image k8s-isolator:dev --name tyk-demo
# then add to helm: --set image.repository=k8s-isolator --set image.tag=dev
```

### Helm chart

The chart in `deploy/helm` installs a ServiceAccount, a ClusterRole and its binding, a ConfigMap with the controller config, and a single-replica Deployment.

```bash
helm upgrade --install k8s-isolator deploy/helm -n k8s-isolator --create-namespace -f my-values.yaml
```

| Value | Default | Description |
|---|---|---|
| `image.repository` | `ghcr.io/fhielpos/k8s-isolator` | Controller image |
| `image.tag` | `latest` | Image tag |
| `interval` | `30s` | Time between reconciles |
| `podCIDR` | `""` | Cluster pod CIDR, passed as `-pod-cidr`. Empty blocks traffic to and from outside the cluster for isolated workloads |
| `resources` | `50m` / `64Mi` requests, `128Mi` memory limit | Controller resources |
| `config` | `isolate: []`, `harden: []` | Controller config, same format as [Config](#config) |

**Notes:**
* The config is declarative: installing with the default (empty) `config` deletes every NetworkPolicy managed by the controller. Always pass your own values, such as `demo/values.yaml`.
* Changes to `config` are applied without restarting the pod, once kubelet refreshes the ConfigMap (up to about a minute).
* The ClusterRole only grants what the controller calls: `list`, `create` and `delete` on NetworkPolicies, `list` on Pods, and `get` and `update` on Deployments. It is cluster-wide because entries can target any namespace.
* The Deployment runs one replica with the `Recreate` strategy: there is no leader election, so two controllers must never run at the same time.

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
go build -o bin/isolator ./cmd/isolator
./bin/isolator -f config.yaml -interval 30s
```

| Flag | Default | Description |
|---|---|---|
| `-f` | `config.yaml` | Config file |
| `-interval` | `30s` | Time between reconciles |
| `-pod-cidr` | `""` | Cluster pod CIDR, such as `10.244.0.0/16` on kind. When set, isolated workloads keep traffic to and from outside the cluster |

The controller reconciles right away and then on every interval until it is stopped with Ctrl-C. It uses the current context of `~/.kube/config`, so check it points to the right cluster before running it.

## Demo

The demo runs on a dedicated kind cluster, `tyk-demo`, with the workloads from `demo/manifests/`. `lumen/courier` calls the `api` Service in `quarry`, `nettle` and `orbit` every 5 seconds and logs `OK` or `FAIL`, so it shows the effect of every change. `orbit/relay-egress` is a user-created NetworkPolicy the controller must never touch.

Each scenario is a values file layered on top of `demo/values.yaml`. Changes reach the controller when kubelet refreshes the ConfigMap, which can take up to a minute.

### Setup

```bash
# Creates the cluster, deploys the workloads and installs the controller from ghcr.io
make all
```

Keep the traffic logs open in a second terminal:

```bash
kubectl --context kind-tyk-demo -n lumen logs -f deploy/courier
```

Before any change, every call succeeds:

```
lumen/courier -> quarry OK: hello from quarry
lumen/courier -> nettle OK: hello from nettle
lumen/courier -> orbit OK: hello from orbit
```

### Isolate lumen/courier from orbit/api

```bash
helm --kube-context kind-tyk-demo upgrade k8s-isolator deploy/helm -n k8s-isolator \
  -f demo/values.yaml -f demo/scenarios/isolate.yaml
kubectl --context kind-tyk-demo get networkpolicy -A
```

The controller creates one NetworkPolicy per side:

```
NAMESPACE   NAME                        POD-SELECTOR
lumen       isolate-incident-140926-a   app=courier
lumen       isolate-incident-141226-a   app=api
nettle      isolate-incident-141226-b   app=api
orbit       isolate-incident-140926-b   app=api
orbit       relay-egress                app=relay
```

Only the isolated pair is blocked; the rest of courier's traffic keeps working:

```
lumen/courier -> quarry OK: hello from quarry
lumen/courier -> nettle OK: hello from nettle
lumen/courier -> orbit FAIL
```

### Turn the isolation off

Removing the entry from the config is enough: Prune deletes the policies the controller no longer needs.

```bash
helm --kube-context kind-tyk-demo upgrade k8s-isolator deploy/helm -n k8s-isolator -f demo/values.yaml
kubectl --context kind-tyk-demo get networkpolicy -A
```

The `incident-140926` policies are gone, `relay-egress` is untouched, and `orbit` is back to `OK`.

### Harden quarry/ledger

`demo/values.yaml` already runs `harden-quarry-ledger` as a dry run, so the preview is in the controller logs:

```bash
# Prints the latest result block for harden-quarry-ledger
kubectl --context kind-tyk-demo -n k8s-isolator logs deploy/k8s-isolator --since=6s \
  | sed -n '/^---$/h; /^---$/!H; /^name: harden-quarry-ledger$/{g;p;q;}'
```

```yaml
---
changes:
- action: set
  field: seccompProfile
  value: RuntimeDefault
- action: keep
  container: ledger
  field: allowPrivilegeEscalation
  value: "false"
- action: set
  container: ledger
  field: capabilities.drop
  value: '[ALL]'
...
dryRun: true
name: harden-quarry-ledger
```

Apply it by setting `dryRun: false`:

```bash
helm --kube-context kind-tyk-demo upgrade k8s-isolator deploy/helm -n k8s-isolator \
  -f demo/values.yaml -f demo/scenarios/harden.yaml
kubectl --context kind-tyk-demo -n quarry rollout status deploy/ledger
kubectl --context kind-tyk-demo -n quarry get deploy ledger -o jsonpath='{.spec.template.spec.containers[0].securityContext}'
```

```json
{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"readOnlyRootFilesystem":true,"runAsNonRoot":true}
```

### Cleanup

```bash
make teardown
```

## Tests

```bash
go test ./... -v
```

**Note:** The fake client ignores `DryRun`, so dry runs are only checked on kind, by hand with the demo.

## What I'd do with more time

* Undo feature:
  - Store the original state in an annotation and use it to revert the changes made by the controller.
  - Same feature can be used for Isolation when a workload already has an existing NetworkPolicy that selects it.
* Custom Resource Definitions:
  - `DryRuns` are only printed on the controller logs, `Isolate` and `Harden` CRDs would provide a better interface to display changes before they are applied.
  - A CRD also allows us to set a `status`, which can provide information about why an `Isolation` or `Harden` config wasn't applied.
* Handle overlapping policies:
  - Merge multiple isolations that target the same workloads into one NetworkPolicy. A CRD would also make this easier.
* Update isolations when an entry changes:
  - Editing an entry's selector doesn't update its NetworkPolicies, since `Create` returns `AlreadyExists`. Server-Side Apply would keep them in sync with the config.
* Metrics:
  - Would publish a series of metrics such as:
    - `k8s_isolator_errors_total`
    - `k8s_isolator_active_isolations`
    - `k8s_isolator_networkpolicies_created`
    - `k8s_isolator_networkpolicies_deleted`
    - `k8s_isolator_hardened_workloads`
* Better Config sync and reconcile loops:
  - Use a framework such as `kubebuilder` to reconcile on changes through watches instead of a fixed time loop.
  - Until then, a ConfigMap checksum annotation on the Deployment would restart the controller on config changes, instead of waiting up to ~1 min for the kubelet sync. I didn't add it to prevent the pod from being restarted and losing the live log stream.
* Integration tests in a real cluster:
  - Use Chainsaw to create custom workloads on a live cluster and assert the outputs.
* Running `go test` in GitHub Actions:
  - Before merging into main there should be a required check with `go test ./...` in it. Right now this is being run manually.
