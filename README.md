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

Embed `provider.Base` for the shared dependencies (Kubernetes client, logger) and helpers.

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
calls `RegisterBackupRoutes`.

`Secrets.EncryptionKey` is optional. When it is set, the provider must encrypt the backup with it
client-side, or reject the request if it can't; it must never fall back to an unencrypted backup.

Maintenance is opt-in the same way:

```go
type Maintenance interface {
	ApplyMaintenance(ctx context.Context, id model.ServiceID) error
}
```

A provider that implements it sets `Maintenance` on every status it returns, to an empty list when
nothing is pending, and calls `RegisterMaintenanceRoutes`. Each pending `model.MaintenanceItem` has
a user-facing `Description` that says how the service is disrupted. `POST /{id}/maintenance` applies
all of them at once and answers `202` before the rollout finishes; return `ErrServiceUnavailable`
(`503`) while the service is not healthy enough for it, and `ErrConflict` (`409`) while it is busy
or changed meanwhile. `Base.PatchUnchanged` returns `ErrConflict` if the resource changed since it
was read.

## Wiring

```go
cfg, _ := config.Load()
k8s, _ := client.NewKubernetesClient(cfg.Kubeconfig)
logger := slog.Default()

routes := map[string]func(*gin.RouterGroup){
	"mysvc": func(g *gin.RouterGroup) {
		p := mysvc.NewProvider(k8s, logger)
		provider.RegisterRoutes(g, p)       // CRUD
		provider.RegisterBackupRoutes(g, p) // backups
		provider.RegisterMaintenanceRoutes(g, p) // maintenance
	},
}

server, _ := api.NewServer(cfg, routes)
server.Run()
```

`RegisterRoutes` mounts the CRUD endpoints under `/api/v1/{name}`; `RegisterBackupRoutes` adds the `/backups` endpoints for providers that implement `Backups`, and `RegisterMaintenanceRoutes` adds `/{id}/maintenance` for those that implement `Maintenance`.

## Detached Jobs

Some operations (backups, restores, migrations) are easier to run as one-shot Kubernetes Jobs, detached from the provider pod.

- `client.JobRunner` (also on `provider.Base` as `Jobs`) — `Run` / `State` / `Delete` / `Replace` a one-shot Job, with an optional owned credentials Secret injected via `secretKeyRef`.
- `provider.ServiceJob` / `ServiceJobSpec` — build a `JobSpec` with a consistent name (`<operation>-<key>`) and identity labels; `BackupStatusFromJob` / `OperationStatusFromJob` map a Job's state to a status.

```go
spec := provider.ServiceJobSpec(provider.ServiceJob{
	Operation: provider.JobOpBackup, MsID: id, MsName: name, Key: backupID,
	Image: img, Command: []string{"/backup"},
	Env: env, Secrets: secrets, // whatever your image reads
	ImagePullSecrets: []string{"regcred"}, // for a private registry
})
err := p.Jobs.Run(ctx, ns, spec)
```

See the package docs and `provider/servicejob_usage_test.go` for details.

## Confidential compute

A create request with `confidentialWorkloadId` asks for a confidential service (CoCo, enclaive
Dyneemes). It and the optional `vhsmAddress` are sent on create and with every backup call, but
not on update, so detect a confidential service on update from `coco.WorkloadAnnotation` on its
pods. Package `coco` has
the building blocks; the provider converts them to its Kubernetes objects:

- `coco.Config` holds the cluster's default vHSM URL, confidential storage class and secret
  backend; the provider fills it from its own config and calls `Validate` at startup. `Resolve`
  picks the vHSM and returns `ErrInvalidArgument` when the cluster isn't set up for CoCo on it,
  including the secret backend's needs (syncer image, or a ClusterSecretStore with ESO).
- `NitrideAnnotations` and `Tolerations` for every enclaved pod, plus `MeshAnnotations` for pods in
  the mesh. Don't set `runtimeClassName`; a webhook sets it from the annotations.
- `ParseVaultRef` turns a `${{ vault['...'] }}` secret into its path below the workload's
  `app-secrets`. Describe the Kubernetes Secrets to fill from the vHSM as `coco.Secrets` and
  pass them to `Config.ApplySecrets`, which creates what is missing and is safe to repeat. When
  the service is deleted, `coco.DeleteSecrets` with the same `Secrets.Name` stops the sync and
  deletes the Secrets. Which backend syncs them is the lib's choice.
- With `Config.UseESO` (needs Dyneemes 1.5 with EAT), `ApplySecrets` creates one
  `ExternalSecret` per Secret, with the Secret's name, in place of the Dyneemes secret syncer. It
  reads through the pre-provisioned ClusterSecretStore that `Config.ClusterSecretStores` maps the
  vHSM URL to. Every Secret needs at least one value from the vHSM. The provider needs `create`
  and `delete` on `externalsecrets.external-secrets.io`. Existing services keep their backend;
  `DeleteSecrets` removes either. `SecretSyncImage`, `Secrets.Name` and `ImagePullSecrets` only
  matter to the syncer.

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
| `KUBECONFIG` | — | kubeconfig path (in-cluster if unset) |
| `ENVIRONMENT` | `development` | `development` / `production` |

This is framework config only. Provider-specific config (storage class, credentials, image versions) belongs in your provider's constructor.

## Development

`make test`, `make lint`, `make mocks`. `make all` runs everything.
