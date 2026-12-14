# tenant-provisioner-operator

A Kubernetes operator (Go, [Kubebuilder](https://book.kubebuilder.io/)) that turns namespace-as-a-service into a one-line API call. Platform teams field a constant stream of "can I get a namespace with X quota" tickets — this operator replaces that workflow with a single cluster-scoped `Tenant` resource.

Built and documented by [Goutham Katikireddy](https://www.linkedin.com/in/gouthamkatikireddy/) ([GitHub](https://github.com/katiki456)) as part of a public AI/platform-infrastructure portfolio ([previous project: k8s-gpu-scheduling-lab](https://github.com/katiki456/k8s-gpu-scheduling-lab)).

## What it does

Create this:

```yaml
apiVersion: tenancy.katiki456.dev/v1alpha1
kind: Tenant
metadata:
  name: acme-data-science
spec:
  displayName: "ACME Data Science"
  owner: ds-team@acme.example
  quota:
    cpu: "8"
    memory: 16Gi
    pods: 30
  isolated: true
```

…and the operator provisions and continuously enforces:

| Object | Purpose |
|---|---|
| `Namespace` `tenant-acme-data-science` | The tenant's home, labeled + annotated with owner metadata |
| `ResourceQuota` | CPU/memory/pod ceilings from `spec.quota` |
| `NetworkPolicy` | Default-deny ingress; only same-namespace traffic admitted (omit with `isolated: false`) |
| `ServiceAccount` + `RoleBinding` | A `tenant-admin` identity bound to the built-in `admin` ClusterRole, scoped to the namespace |

```console
$ kubectl get tenants
NAME                NAMESPACE                   READY   AGE
acme-data-science   tenant-acme-data-science    True    12s
```

## How it works

An operator is just a program that watches the Kubernetes API for objects of a custom type and continuously drives the cluster toward whatever those objects declare. This one watches `Tenant` objects.

```mermaid
%%{init: {"theme": "dark", "themeVariables": {"fontSize": "18px"}, "flowchart": {"nodeSpacing": 70, "rankSpacing": 55}}}%%
flowchart TD
    U[kubectl apply Tenant] --> API[Kubernetes API server]
    API -->|watch event| C[TenantReconciler]
    C -->|CreateOrUpdate| NS[Namespace]
    C -->|CreateOrUpdate| RQ[ResourceQuota]
    C -->|CreateOrUpdate| NP[NetworkPolicy]
    C -->|CreateOrUpdate| SA[ServiceAccount]
    C -->|CreateOrUpdate| RB[RoleBinding → ClusterRole admin]
    C -->|status update| API
    NS & RQ & NP & SA & RB -.->|owned-object watch:\nany change triggers re-reconcile| C
```

What happens when you `kubectl apply` a Tenant, step by step:

1. **The CRD** (`config/crd/bases/`, generated from `api/v1alpha1/tenant_types.go`) teaches the API server the `Tenant` schema — validation, defaults (`cpu: "4"`, `pods: 20`, `isolated: true`), and the printer columns you see in `kubectl get tenants`.
2. **The manager** (`cmd/main.go`) starts the controller with a watch on `Tenant` plus watches on every child type it creates (`Owns(...)` in `SetupWithManager`).
3. **A watch event fires** — the API server streams the new Tenant to the controller, which queues a reconcile request.
4. **`Reconcile()` runs** (`internal/controller/tenant_controller.go`). It doesn't "do steps once" — it *converges*: each child object goes through `controllerutil.CreateOrUpdate`, which creates the object if missing or patches it back to spec if it drifted. Running reconcile twice, or fifty times, produces the same result (idempotency).
5. **Owner references** are stamped on every child. This is what makes `kubectl delete tenant` cascade — the garbage collector deletes the namespace and everything in it. No finalizer code needed.
6. **Status is reported last**: a `Ready` condition (with `observedGeneration`) flips to `True` only after every child succeeded, or to `False` with a reason like `QuotaFailed` if anything broke.
7. **Drift correction is free** after step 2: because the controller `Owns()` its children, somebody hand-editing the ResourceQuota fires a watch event, which re-queues the Tenant, which reverts the edit. There's a test proving this in `internal/controller/tenant_controller_test.go`.

### Code map

| Path | What it is |
|---|---|
| `api/v1alpha1/tenant_types.go` | The API: `TenantSpec`/`TenantStatus` structs + kubebuilder markers that generate the CRD |
| `internal/controller/tenant_controller.go` | The reconciler — all provisioning logic lives here (~280 lines) |
| `internal/controller/tenant_controller_test.go` | envtest specs: provisioning, drift reversion, isolation opt-out |
| `cmd/main.go` | Manager bootstrap (scaffolded; wires the reconciler in) |
| `config/crd/`, `config/rbac/` | Generated CRD + the operator's own RBAC (from `+kubebuilder:rbac` markers) |
| `config/samples/` | A ready-to-apply example Tenant |

## Design notes (the interesting bits)

- **Cluster-scoped CRD, namespaced children.** `Tenant` is cluster-scoped; every child carries a controller owner-reference, so `kubectl delete tenant` cascades through the garbage collector — no finalizers needed.
- **Drift reversion.** The controller `Owns()` everything it creates. If someone hand-edits the quota, the watch fires and the next reconcile puts it back (covered by a test).
- **Idempotent reconciles** via `controllerutil.CreateOrUpdate` — the reconciler converges from any starting state rather than assuming create-once.
- **Status conditions** follow API conventions: a single `Ready` condition with `observedGeneration`, set `False` with a reason on any child failure.
- **RoleRef immutability** is respected — the RoleBinding's `roleRef` is only set at creation, since Kubernetes rejects updates to it.

## Running it

Prereqs: Go 1.25.7 or newer (see [`go.mod`](go.mod)), Docker, kubectl, and a cluster (kind works).

```bash
make install            # install the Tenant CRD
make run                # run the controller locally against current kubecontext
kubectl apply -k config/samples/
kubectl get tenant acme-data-science -o yaml   # watch Ready flip to True
```

Or deploy in-cluster:

```bash
make docker-build docker-push IMG=<registry>/tenant-provisioner-operator:v0.1.0
make deploy IMG=<registry>/tenant-provisioner-operator:v0.1.0
```

## Tests

Behavioral tests run against a real API server via [envtest](https://book.kubebuilder.io/reference/envtest.html) (no mocks):

```bash
make test
```

Covered: full child-object provisioning + status, out-of-band quota edits being reverted, and the `isolated: false` opt-out deleting the NetworkPolicy. Controller package coverage ~79%.

## Roadmap

- [ ] LimitRange defaults per tenant
- [ ] Tenant-level GPU quota (`nvidia.com/gpu`) — ties into [k8s-gpu-scheduling-lab](https://github.com/katiki456/k8s-gpu-scheduling-lab)
- [ ] Validating webhook (reject quota shrink below current usage)
- [ ] Helm chart

## License

Apache 2.0
