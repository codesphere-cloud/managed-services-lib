// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package model

import "time"

// ServiceInfo identifies the service a request is about. The library fills it
// from the contract's service-level fields; Name and Version are nil when not
// sent
type ServiceInfo struct {
	ID      ServiceID
	TeamID  int
	Name    *string
	Version *string
}

type ServiceInfoBackup struct {
	MsID   ServiceID
	TeamID int
	MsName *string
}

// ServiceID is a unique identifier for a managed service instance.
type ServiceID string

// BackupId is a unique identifier for a managed service backup.
type BackupId string

// PlanSpec is the {"parameters": ...} envelope the contract wraps a plan in.
type PlanSpec[Params any] struct {
	Parameters Params `json:"parameters"`
}

// ServiceStatus is the per-service value of the status response. Build it with
// NewServiceStatus, which applies the contract's plan.parameters wrapper.
type ServiceStatus[PlanParams, Config, Details any] struct {
	Plan       PlanSpec[PlanParams] `json:"plan"`
	Config     Config               `json:"config"`
	Details    Details              `json:"details"`
	Pause      *bool                `json:"pause,omitempty"`
	Error      *string              `json:"error,omitempty"`
	Backups    *ServiceBackups      `json:"backups,omitempty"`
	Conditions *Conditions          `json:"conditions,omitempty"`
	// Utilization is the current usage of each resource parameter the provider
	// declares with reportsUtilization, keyed by the parameter name and in its
	// unit. Leave a key out if its usage can't be determined.
	Utilization map[string]float64 `json:"utilization,omitempty"`
	// A provider that implements provider.Maintenance reports an empty list when
	// nothing is pending; nil leaves the field out, i.e. maintenance isn't supported.
	Maintenance []MaintenanceItem `json:"maintenance,omitzero"`
	Version     string            `json:"version,omitempty"`
}

// HealthStatus says whether the service currently works for its users,
// independent of whether its requested configuration is applied.
type HealthStatus string

const (
	HealthHealthy   HealthStatus = "healthy"
	HealthDegraded  HealthStatus = "degraded"
	HealthUnhealthy HealthStatus = "unhealthy"
	HealthUnknown   HealthStatus = "unknown"
)

// HealthMessageMaxLen is the longest message Codesphere accepts.
const HealthMessageMaxLen = 500

// Health is the contract's conditions.health. Message says what is wrong and
// is shown to the user as is.
type Health struct {
	Status  HealthStatus `json:"status"`
	Message string       `json:"message,omitempty"`
}

// Conditions are signals about the service beyond its configuration.
type Conditions struct {
	// Health is omitted while the service is paused.
	Health *Health `json:"health,omitempty"`
}

// MaintenanceStatus is the state of a MaintenanceItem.
type MaintenanceStatus string

const MaintenancePending MaintenanceStatus = "pending"

// MaintenanceItem is one entry of the status' maintenance list. Description is
// shown to the user as is and should say how the service is disrupted.
type MaintenanceItem struct {
	Status      MaintenanceStatus `json:"status"`
	Description string            `json:"description"`
}

// RecoverFrom, sent only on create, asks the provider to restore the new
// service instead of provisioning it empty: either from the backup ID, or
// (point-in-time recovery) from service MsID's backups as close to Time as
// possible. MsID does not need to exist anymore.
type RecoverFrom struct {
	ID      BackupId           `json:"id,omitempty" binding:"required_without=MsID,excluded_with=MsID"`
	MsID    ServiceID          `json:"msId,omitempty" binding:"required_without=ID"`
	Time    *time.Time         `json:"time,omitempty" binding:"required_with=MsID,excluded_without=MsID"`
	Config  BackupStoreConfig  `json:"config"`
	Secrets BackupStoreSecrets `json:"secrets"`
}

// ServiceBackups is the contract's service-level backups section
type ServiceBackups struct {
	// Enabled is reconciled by Codesphere in one direction only: a change from
	// true to false is sent on update, and the provider must stop backing up the
	// service (existing backups are kept). Codesphere never sends true to turn
	// backups back on, so true or nil on update is a no-op. In status it reports
	// whether the service is currently backed up.
	Enabled *bool `json:"enabled,omitempty"`
}

// BackupStatus is the backup-status response contract expected by Codesphere:
// whether the backup exists (was taken successfully) and, if it failed, why.
type BackupStatus struct {
	Exists bool   `json:"exists"`
	Error  string `json:"error,omitempty"`
}

// BackupStoreConfig is the backup store config Codesphere sends on backup requests
// and in recoverFrom.
type BackupStoreConfig struct {
	Type        string `json:"type" binding:"required,eq=s3"`
	EndpointURL string `json:"endpointUrl" binding:"required,url"`
	// Permissive: up to 255 characters is the union of the S3-compatible
	// naming rules (Ceph's relaxed names include AWS and GCS names).
	// Store-specific rules are left to the store.
	Bucket      string `json:"bucket" binding:"required,max=255"`
	Prefix      string `json:"prefix,omitempty" binding:"startsnotwith=/,endsnotwith=/"`
	AccessKeyID string `json:"accessKeyId" binding:"required"`
}

// BackupStoreSecrets holds the backup store's secret key and, optionally, the
// key to encrypt backups with.
type BackupStoreSecrets struct {
	SecretKey string `json:"secretKey" binding:"required"`
	// EncryptionKey, when set, asks the provider to encrypt the backup
	// client-side with it before it reaches the store; restoring needs the
	// same key. A provider that cannot encrypt must reject a request that
	// sets it rather than back up unencrypted.
	EncryptionKey string `json:"encryptionKey,omitempty" binding:"omitempty,min=16"`
}

// Path returns the store location as bucket[/prefix].
func (s BackupStoreConfig) Path() string {
	if s.Prefix == "" {
		return s.Bucket
	}
	return s.Bucket + "/" + s.Prefix
}
