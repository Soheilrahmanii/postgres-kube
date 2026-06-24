# postgres-operator

A production-grade PostgreSQL Kubernetes Operator built with [Kubebuilder](https://book.kubebuilder.io/).
Manages the full lifecycle of PostgreSQL clusters on Kubernetes — provisioning, scaling, version upgrades, backups, and safe deletion.

---

## Features

- **Declarative PostgreSQL clusters** — define a `PostgreSQL` CR and the operator handles everything else
- **StatefulSet management** — creates and reconciles pods, PVCs, and pod DNS via headless Service
- **Self-healing** — detects and repairs drift (deleted StatefulSet, Services, Secrets) within 30 seconds
- **Scaling** — change `spec.replicas`, operator updates the StatefulSet immediately
- **Version upgrades** — change `spec.version`, operator performs a rolling restart
- **Scheduled backups** — enables a `pg_dump` CronJob with configurable schedule and storage destination
- **Safe deletion** — finalizer cleans up PVCs before the CR is removed
- **Prometheus metrics** — reconcile counters, durations, cluster phase, and ready replica gauges at `:8080/metrics`

---

## Architecture

```
User writes PostgreSQL CR
        │
        ▼
┌─────────────────────────────────────────┐
│         postgres-operator pod           │
│                                         │
│  Reconcile()                            │
│    ├── reconcileSecret()                │
│    ├── reconcileServices()              │
│    ├── reconcileStatefulSet()           │
│    ├── reconcileBackup()                │
│    └── updateStatus()                   │
└─────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────┐
│  Owned resources (in user namespace)    │
│                                         │
│  StatefulSet   mydb                     │
│  Service       mydb          (ClusterIP)│
│  Service       mydb-headless (headless) │
│  Secret        mydb-postgres-secret     │
│  PVC           data-mydb-0              │
│  CronJob       mydb-backup  (optional)  │
└─────────────────────────────────────────┘
```

---

## Prerequisites

| Tool | Version | Purpose |
|------|---------|---------|
| Go | 1.23+ | Build the operator |
| Docker | 20.10+ | Build the container image |
| kubectl | 1.29+ | Interact with the cluster |
| kind | 0.22+ | Local Kubernetes cluster |

---

## Quick Start

### 1. Create a kind cluster

```bash
kind create cluster --name postgres-operator
```

### 2. Install the CRD

```bash
make install
```

### 3. Run the controller locally (out-of-cluster)

```bash
make run-local
```

### 4. Apply a sample PostgreSQL CR

In a second terminal:

```bash
make sample-apply
kubectl get pg -w
```

### 5. Verify owned resources

```bash
kubectl get statefulset,svc,secret,pvc -l db.soheil.io/cluster=mydb
```

---

## Deploy into the cluster (in-cluster)

```bash
make deploy-local IMG=postgres-operator:latest
```

The operator runs in the `postgres-operator-system` namespace.
Metrics are available at `http://<pod-ip>:8080/metrics`.

---

## The `PostgreSQL` Custom Resource

```yaml
apiVersion: db.soheil.io/v1alpha1
kind: PostgreSQL
metadata:
  name: mydb
  namespace: default
spec:
  replicas: 1                      # min: 1
  version: "16"                    # "14" | "15" | "16"
  storageSize: "10Gi"
  storageClassName: standard       # omit to use cluster default
  databaseName: appdb
  resources:
    requestsCpu: "250m"
    requestsMemory: "256Mi"
    limitsCpu: "500m"
    limitsMemory: "512Mi"
  backup:
    enabled: false
    schedule: "0 2 * * *"
    storageLocation: "s3://my-bucket/postgres"
    retentionDays: 7
```

### Status fields

```yaml
status:
  phase: Running         # Pending|Initializing|Running|Upgrading|Failed|Terminating
  readyReplicas: 1
  currentVersion: "16"
  statefulSetName: mydb
  serviceName: mydb
  headlessServiceName: mydb-headless
  backupCronJobName: mydb-backup   # only when backup.enabled=true
  observedGeneration: 3
  conditions:
    - type: Ready        # True when all replicas are ready
    - type: Available    # True when at least one replica is ready
    - type: Degraded     # True when ready < desired replicas
```

### Short names

```bash
kubectl get pg        # postgresqls
kubectl get psql      # postgresqls
kubectl get databases # category alias
```

---

## Makefile reference

| Target | Description |
|--------|-------------|
| `make run-local` | Run controller against current kubeconfig (out-of-cluster) |
| `make test` | Run all tests (downloads envtest binaries automatically) |
| `make install` | Install CRDs into current cluster |
| `make uninstall` | Remove CRDs |
| `make sample-apply` | Apply the basic sample PostgreSQL CR |
| `make sample-apply-backup` | Apply the backup-enabled sample CR |
| `make sample-delete` | Delete all sample CRs |
| `make kind-load` | Build + load image into kind cluster |
| `make deploy-local` | kind-load + deploy + wait for rollout |
| `make undeploy` | Remove all operator resources from cluster |
| `make status` | `kubectl get pg -A -o wide` |
| `make logs` | Tail controller logs from in-cluster pod |
| `make generate` | Regenerate DeepCopy methods |
| `make manifests` | Regenerate CRD YAML and RBAC |

---

## Running tests

```bash
make test                                        # all tests
go test ./internal/controller/builders/... -v   # unit tests only (no cluster)
go test ./internal/controller/... -v            # integration tests (envtest)
```

Test coverage: **89% builders**, **77% controller**.

---

## Project layout

```
.
├── api/v1alpha1/
│   ├── postgresql_types.go            # CRD schema — Spec, Status, Phase, BackupSpec
│   └── zz_generated.deepcopy.go      # generated
├── cmd/main.go                        # manager entry point
├── config/
│   ├── crd/bases/                     # generated CRD YAML
│   ├── manager/                       # Deployment manifest
│   ├── rbac/                          # ClusterRole and bindings
│   ├── default/                       # Kustomize overlay
│   └── samples/                       # example PostgreSQL CRs
├── internal/
│   ├── controller/
│   │   ├── postgresql_controller.go   # Reconcile loop + finalizer
│   │   └── builders/
│   │       ├── labels.go
│   │       ├── services.go
│   │       ├── statefulset.go
│   │       └── backup.go
│   └── metrics/metrics.go
├── Dockerfile
├── Makefile
├── RUNBOOK.md
└── LICENSE
```

---

## License

Apache License 2.0 — see [LICENSE](LICENSE).
