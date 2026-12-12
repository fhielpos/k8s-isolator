# k8s-isolator

## Starting point

I will try to keep this as basic as possible and only use `client-go` instead of `kubebuilder` or other frameworks.

Will use Kind with the default CNI, meaning I will mostly focus in using the vanilla NetworkPolicies. This brings some limitations since NetworkPolicies can only `Allow` traffic and not directly `Deny` it.

## Design

### Isolator

Isolator will first check both of the affected namespaces and look for NetworkPolicies, if there aren't any, we will create the necessary isolating NetworkPolicies.

In a next feature, we will look for already existing policies and patch them, only if an `Enforce` flag is set. This is a dangerous feature since the policies could be owned by an external resource such as a Helm release or Flux / Argo.

**Limitations**:
* The current approach also blocks any traffic from outside the cluster.

### Hardener

Not planned / designed yet

## Deploy

### Kind setup

```bash
# Create cluster
kind create cluster --name tyk-isolator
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
    dryRun: true # The controller will only print the NetworkPolicies manifest on it's logs instead of applying
    enforce: true # TODO: The controller will modify any existing NetworkPolicies not owned by itself
    a:
        namespace: workload-a-namespace
        selector:
            app: foo
    b:
        namespace: workload-b-namespace
        selector:
            app: bar
```

### Run

```bash
go run cmd/isolator/main.go
```
