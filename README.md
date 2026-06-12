# tenant-provisioner-operator

A Kubernetes operator (Go, [Kubebuilder](https://book.kubebuilder.io/)) that turns namespace-as-a-service into a one-line API call. Platform teams field a constant stream of "can I get a namespace with X quota" tickets — this operator replaces that workflow with a single cluster-scoped `Tenant` resource.

Built and documented by [Goutham Katikireddy](https://www.linkedin.com/in/goutham-katikireddy) as part of a public AI/platform-infrastructure portfolio ([previous project: k8s-gpu-scheduling-lab](https://github.com/katiki456/k8s-gpu-scheduling-lab)).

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

## Design notes (the interesting bits)

- **Cluster-scoped CRD, namespaced children.** `Tenant` is cluster-scoped; every child carries a controller owner-reference, so `kubectl delete tenant` cascades through the garbage collector — no finalizers needed.
- **Drift reversion.** The controller `Owns()` everything it creates. If someone hand-edits the quota, the watch fires and the next reconcile puts it back (covered by a test).
- **Idempotent reconciles** via `controllerutil.CreateOrUpdate` — the reconciler converges from any starting state rather than assuming create-once.
- **Status conditions** follow API conventions: a single `Ready` condition with `observedGeneration`, set `False` with a reason on any child failure.
- **RoleRef immutability** is respected — the RoleBinding's `roleRef` is only set at creation, since Kubernetes rejects updates to it.

## Running it

Prereqs: Go 1.23+, Docker, kubectl, and a cluster (kind works).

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
