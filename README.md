# managed-services-lib

[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![CI](https://github.com/codesphere-cloud/managed-services-lib/actions/workflows/ci.yml/badge.svg)](https://github.com/codesphere-cloud/managed-services-lib/actions/workflows/ci.yml)
[![Security](https://github.com/codesphere-cloud/managed-services-lib/actions/workflows/security.yml/badge.svg)](https://github.com/codesphere-cloud/managed-services-lib/actions/workflows/security.yml)

Core library for building [Codesphere managed-service provider backends](https://docs.codesphere.com/managed-services/create-custom-rest-backend). Implement one interface; the library serves it over the Codesphere REST contract.

Not a runnable service. Start from [managed-services-template](https://github.com/codesphere-cloud/managed-services-template) for a working server with an example provider, Dockerfile, and CI.

## Install

```bash
go get github.com/codesphere-cloud/managed-services-lib
```

Go 1.26+.

## Provider interface

```go
type Provider[PlanParams, Config, Secrets, Details, UpdateParams any] interface {
	Create(ctx context.Context, req CreateRequest[PlanParams, Config, Secrets]) error
	List(ctx context.Context) ([]model.ServiceID, error)
	GetStatus(ctx context.Context, ids []model.ServiceID) (map[model.ServiceID]ServiceStatus[PlanParams, Config, Details], error)
	Update(ctx context.Context, req UpdateRequest[UpdateParams]) error
	Delete(ctx context.Context, id model.ServiceID) error
}
```


```go
type ServiceInfo struct { // in package model
	ID      ServiceID
	Name    *string // user-facing service name, nil if not sent
	TeamID  int
	Version *string // key of your versions, nil if not sent
}

type CreateRequest[PlanParams, Config, Secrets any] struct {
	model.ServiceInfo
	CustomSubdomain *string
	Plan            PlanParams // contents of plan.parameters
	Config          Config
	Secrets         Secrets
	RecoverFrom     *model.RecoverFrom // set when restoring into a new service

	ConfidentialWorkloadID *string // set when the service must run confidentially
	VHSMAddress            *string // overrides the cluster's default vHSM
}

type UpdateRequest[UpdateParams any] struct {
	model.ServiceInfo
	CustomSubdomain *string
	Pause           *bool                 // nil = leave as is
	Params          UpdateParams          // your partial PATCH payload
	Backups         *model.ServiceBackups // nil = leave backups as is
}
```

The contract's service-level fields arrive together in the embedded `ServiceInfo`, so read them
as `req.ID`, `req.Name` and so on.

The split between the contract and your provider is visible in the signatures — you never declare
the contract's own fields or envelopes yourself:

| The contract defines | You define |
|---|---|
| `id`, `name`, `teamId`, `version` — in `ServiceInfo`; `customSubdomain` on the request struct | `PlanParams` — contents of `plan.parameters` |
| `pause` on update, and `pause` in the status response | `Config` — contents of `config` |
| the `plan: {parameters: …}` wrapper, unwrapped on the way in and re-wrapped on the way out | `Secrets` — contents of `secrets` |
| `msId`, `msName`, `teamId` (in `ServiceInfoBackup`) and `retentionDays` on backup requests | `Details` — read-only status data (hostnames, ports, readiness) |
| the `{plan, config, details, pause, conditions, utilization, maintenance, version}` status envelope (`ServiceStatus`) | `UpdateParams` — your partial `PATCH` payload |
| HTTP status codes and error mapping | |

`PATCH` bodies are partial, so make `UpdateParams` fields pointers to tell "not sent" from "sent
empty". 

Build status values with `provider.NewServiceStatus(plan, config, details, pause, error, health)`.
`health` says whether the service works for its users (`healthy`, `degraded`, `unhealthy`,
`unknown`, plus an optional message); pass `nil` if you can't tell. It is dropped while the
service is paused. Set `Utilization` on the result for the resource parameters you declare with
`reportsUtilization`, and `Version` to the service's key of your `versions`. The library passes
`version` through unchecked; reject unknown ones with `ErrInvalidArgument`.

For storage utilization, `client.NewPrometheusClient` queries Prometheus's
`kubelet_volume_stats_used_bytes` using one full-name RE2 expression per service.
Prometheus discovers all matching PVCs, including replicas beyond the desired
count. The helper returns the fullest available PVC for each service, rounded
to whole MiB, and uses a two-second timeout (or the caller's shorter deadline).
An empty Prometheus URL disables reporting. Call it once in `GetStatus` and
attach only available values to the status for existing services:

```go
patterns := map[client.ServiceLocation]string{
	// OpenSearch: clusterName is the OpenSearchCluster name, not necessarily its service ID.
	{Namespace: namespace, ID: id}: `data-` + regexp.QuoteMeta(clusterName) + `-nodes-[0-9]+`,
	// ClickHouse: chiClusterName is the installation's cluster name (e.g. "main").
	{Namespace: chiNamespace, ID: chiID}: `data-chi-` + regexp.QuoteMeta(string(chiID)) + `-` + regexp.QuoteMeta(chiClusterName) + `-0-[0-9]+-0`,
}
prometheus := client.NewPrometheusClient(prometheusURL)
used, err := prometheus.StorageUsedMiBMatching(ctx, patterns)
if err != nil {
	logger.WarnContext(ctx, "failed to read storage utilization", "error", err)
}
// For each existing service, after constructing its status:
if mib, ok := used[client.ServiceLocation{Namespace: namespace, ID: id}]; ok {
	status.Utilization = map[string]float64{"storage": mib}
}
```

Failures do not need to fail `GetStatus`; the returned map may contain partial
results alongside an error. Missing PVC samples are omitted, so a service's
maximum may not include every replica. Leave unavailable metrics out rather
than reporting zero. The storage parameter must be declared in MiB for these
values to match its unit. Escape literal names and IDs with `regexp.QuoteMeta`.
Expressions match entire PVC names and only within the service's namespace. If
multiple services in a namespace match the same PVC, that sample is omitted and
an error is returned.

Package `provider` holds the contract: the interfaces, request types and errors. It depends on
neither gin nor Kubernetes. Package `api` serves it over HTTP. Packages `api`, `provider`, `model`
and `client` do not depend on Kubernetes. A provider that runs on Kubernetes uses package `kube`
too, which also holds the label keys and conventions such as `kube.NamespaceForTeam`. The provider
builds and keeps its own controller-runtime `client.Client` with `kube.NewClient`, choosing its
field owner and, for typed custom resources, its scheme, which must include client-go's types too.
The field owner is required: `JobRunner` writes with server-side apply.

The helpers in `kube` take the smallest client interface they need:

- `FindServiceNamespace` and `ListByLabel` find services by their labels.
- `StoredReplicas` reads a replica count from an annotation.
- `DeleteIfExists` succeeds if the object is already gone or its CRD isn't installed.
- `JSONPatch` changes one element of a list in a custom resource whose CRD has no list-type
  markers, where server-side apply and merge patches can only replace the whole list. Pass it to the
  client's `Patch`, or to `PatchUnchanged` to apply it only while the object is unchanged.
- `Ref` names an object to delete or patch without a Go type.

Errors that `HandleError` does not know go to the mappers passed to `api.RegisterRoutes`, in order,
and answer a generic `500` if none maps them. `kube.HTTPError` maps Kubernetes conflicts to `409`, a
missing namespace to `404`, and other API errors, a missing CRD and an unreachable API server to
`502`; map a missing or invalid object yourself where it means something to the caller.

Backups are an **opt-in capability**:

```go
type Backups interface {
	TakeBackup(ctx context.Context, req BackupRequest) error
	GetBackupStatus(ctx context.Context, req BackupRequest) (model.BackupStatus, error)
	DeleteBackup(ctx context.Context, req BackupRequest) error
}
```

`BackupRequest` embeds `model.ServiceInfoBackup` (`MsID`, `MsName`, `TeamID`) and carries
`BackupID`, the backup store's `Config` (`model.BackupStoreConfig`) and `Secrets`
(`model.BackupStoreSecrets`), and `RetentionDays`.
The same store arrives in `CreateRequest.RecoverFrom`, which names either a backup `ID` or, for
point-in-time recovery, a source `MsID` and `Time`. Both are validated against their `binding`
tags before your provider is called. A provider that supports backups implements `Backups` and
gets its routes from `RegisterRoutes`.

`Secrets.EncryptionKey` is optional. When it is set, the provider must encrypt the backup with it
client-side, or reject the request if it can't; it must never fall back to an unencrypted backup.

Maintenance is opt-in the same way:

```go
type Maintenance interface {
	ApplyMaintenance(ctx context.Context, id model.ServiceID) error
}
```

A provider that implements it sets `Maintenance` on every status it returns, to an empty list when
nothing is pending, and gets the route from `RegisterRoutes`. Each pending `model.MaintenanceItem` has
a user-facing `Description` that says how the service is disrupted. `POST /{id}/maintenance` applies
all of them at once and answers `202` before the rollout finishes; return `ErrServiceUnavailable`
(`503`) while the service is not healthy enough for it, and `ErrConflict` (`409`) while it is busy
or changed meanwhile.

## Wiring

```go
cfg, _ := config.Load()
k8s, _ := kube.NewClient(ctrlclient.Options{FieldOwner: "ms-mysvc"})
clientset, _ := kube.NewClientset() // only for JobRunner's pod logs
logger := slog.Default()

routes := map[string]func(*gin.RouterGroup){
	"mysvc": func(g *gin.RouterGroup) {
		p := mysvc.NewProvider(k8s, clientset, logger)
		api.RegisterRoutes(g, p, kube.HTTPError)
	},
}

server, _ := api.NewServer(cfg, routes)
server.Run()
```

[`internal/example`](internal/example) is a whole provider wired this way, using only the
exported API, with a test that drives it over HTTP against fake clients. A breaking change fails
to compile there first; change it with the lib, and its diff is the providers' migration.

`RegisterRoutes` mounts the CRUD endpoints under `/api/v1/{name}`, the `/backups` endpoints if the
provider implements `Backups`, and `/{id}/maintenance` if it implements `Maintenance`. Assert the
capabilities you mean to offer, e.g. `var _ provider.Backups = (*Provider)(nil)`, so a changed
method signature fails to compile instead of dropping the routes.

## Detached Jobs

Some operations (backups, restores, migrations) are easier to run as one-shot Kubernetes Jobs, detached from the provider pod.

- `kube.JobRunner` (`kube.NewJobRunner(k8s, clientset.CoreV1())`) — `Run` / `State` / `Delete` / `Replace` a one-shot Job, with an optional credentials Secret, owned by the Job, server-side applied on every `Run` and injected via `secretKeyRef`.
- `kube.ServiceJob` — its `Spec` names a `JobSpec` `<operation>-<key>` and adds the service's identity labels; `BackupStatusFromJob` maps a Job's state to the backup status.

```go
spec := kube.ServiceJob{
	Operation: kube.JobOpBackup, MsID: id, MsName: name, Key: backupID,
}.Spec(kube.JobSpec{
	Image: img, Command: []string{"/backup"},
	Env: env, Secrets: secrets, // whatever your image reads
	ImagePullSecrets: []string{"regcred"}, // for a private registry
})
err := p.jobs.Run(ctx, ns, spec)
```

See the package docs and `kube/servicejob_usage_test.go` for details.

## Confidential compute

A create request with `confidentialWorkloadId` asks for a confidential service (CoCo, enclaive
Dyneemes). It and its `vhsmAddress` are sent on create and with every backup call, but
not on update, so detect a confidential service on update from `coco.WorkloadAnnotation` on its
pods. Package `coco` has
the building blocks; the provider converts them to its Kubernetes objects:

- `coco.Config` holds the cluster's confidential storage class and the pre-provisioned
  ClusterSecretStore of each vHSM URL it serves; the provider fills it from its own config and
  calls `Validate` at startup. `Resolve` takes the request's `vhsmAddress`, which a confidential
  create must have, and returns the service's `coco.Target`, or `ErrInvalidArgument` when no
  store serves it. A provider with volumes rejects an empty `Target.StorageClass` itself.
- `NitrideAnnotations` and `Tolerations` for every enclaved pod, plus `MeshAnnotations` for pods in
  the mesh. Don't set `runtimeClassName`; a webhook sets it from the annotations.
- `ParseVaultRef` turns a `${{ vault['...'] }}` secret into its path below the workload's
  `app-secrets`. Describe the Kubernetes Secrets to fill from the vHSM as `coco.Secrets` and pass
  them to `Target.ApplySecrets`. It creates one `ExternalSecret` per Secret, with the Secret's
  name, for the confidential External Secrets Operator (Dyneemes 1.5 with EAT), only what is
  missing, so it is safe to repeat. Every Secret needs at least one value from the vHSM. When the
  service is deleted, `coco.DeleteSecrets` deletes the ExternalSecrets, the Secrets and the secret
  syncer of a service created before ESO. The provider needs `create` and `delete` on
  `externalsecrets.external-secrets.io`.

## Telemetry

Call `telemetry.Setup` once at startup and its shutdown func on exit:

```go
shutdown, err := telemetry.Setup(ctx, "ms-backend-mysvc")
defer shutdown(context.Background())
```

It exports over OTLP to `OTEL_EXPORTER_OTLP_ENDPOINT` and does nothing when that is unset.
Instrumented out of the box: incoming requests (`http.server.*`, except `/health` and `/ready`),
Kubernetes API calls (`http.client.*`) and Go runtime metrics, as metrics and traces. Add your own metrics with
`otel.Meter(...)`, and wrap other HTTP clients with `telemetry.Transport`.

Logs stay JSON on stdout. Wrap your handler with `telemetry.LogHandler` so lines logged with a
request context (`InfoContext` etc., and the server's own request log) get `trace_id` and `span_id`:

```go
slog.SetDefault(slog.New(telemetry.LogHandler(slog.NewJSONHandler(os.Stdout, nil))))
```

## Configuration

`config.Load()` reads these environment variables:

| Variable | Default | |
|----------|---------|--|
| `PORT` | `8080` | HTTP port |
| `API_KEY` | — | auth key (off if unset) |
| `ENVIRONMENT` | `development` | `development` / `production` |

This is framework config only. Provider-specific config (storage class, credentials, image versions) belongs in your provider's constructor.

## Development

`make test`, `make lint`, `make mocks`. `make all` runs everything.
