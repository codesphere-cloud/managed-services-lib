// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"maps"

	"github.com/codesphere-cloud/managed-services-lib/model"
)

// Operation prefixes for detached service Jobs. Each becomes the Job name prefix
// and identifies the kind of work. Providers running other detached work can use
// their own prefix with ServiceJob directly.
const (
	JobOpBackup       = "backup"
	JobOpDeleteBackup = "delete-backup"
	JobOpRestore      = "restore"
)

// operationKeyLabels maps an operation to the identity label its Key is stamped
// under, so every Job of that kind carries a consistent, discoverable label
// without the caller having to remember it. Operations absent from this map
// (restore, provider-defined kinds) carry only the ServiceIDLabel.
var operationKeyLabels = map[string]string{
	JobOpBackup:       BackupIDLabel,
	JobOpDeleteBackup: BackupIDLabel,
}

// ServiceJob identifies a detached one-shot operation run on behalf of a
// managed service — a backup, backup deletion, restore-on-create and so on.
// Spec applies its naming and identity-label conventions to a JobSpec, so every
// provider's operations are named and labelled consistently.
type ServiceJob struct {
	// Operation is the job kind; it becomes the Job name prefix (one of the JobOp
	// constants, or a provider-defined prefix). Known operations also fix which
	// identity label the Key is stamped under (see operationKeyLabels).
	Operation string
	// MsID is the service the job acts on. It is always stamped as ServiceIDLabel
	// so the Job is discoverable and cleaned up with the service.
	MsID string
	// MsName is the user-facing service name. When set, it is stamped (sanitized)
	// as NameLabel so the Job is identifiable by name in observability tooling.
	MsName *string
	// Key uniquely identifies the job within its Operation, becoming the Job name
	// suffix and idempotency key. Use the backup ID for per-backup operations, or
	// the MsID for whole-service operations (e.g. restore).
	Key string
}

// ServiceJobName is the Job naming convention: "<operation>-<key>". It is stable
// per operation and key so Run is idempotent and State/Delete resolve the same
// Job. Keep keys short: the result must stay within the 63-char DNS-1123 limit.
func ServiceJobName(operation, key string) string {
	return operation + "-" + key
}

// Spec returns spec named "<operation>-<key>" and labelled with the service's
// identity: ServiceIDLabel from MsID, NameLabel from MsName only, and for
// operations with a registered key label (see operationKeyLabels) the Key under
// that label. spec.Labels ride along but cannot override these. Every other
// field of spec passes through.
func (j ServiceJob) Spec(spec JobSpec) JobSpec {
	labels := map[string]string{}
	maps.Copy(labels, spec.Labels)
	labels[ServiceIDLabel] = j.MsID

	// Drop a caller-set NameLabel, so a missing or unusable name leaves none.
	delete(labels, NameLabel)
	if j.MsName != nil {
		if v := SanitizeLabelValue(*j.MsName); v != "" {
			labels[NameLabel] = v
		}
	}

	if keyLabel := operationKeyLabels[j.Operation]; keyLabel != "" {
		labels[keyLabel] = j.Key
	}
	spec.Name = ServiceJobName(j.Operation, j.Key)
	spec.Labels = labels
	return spec
}

// BackupJobName is the name of the Job that takes a backup.
func BackupJobName(backupID model.BackupId) string {
	return ServiceJobName(JobOpBackup, string(backupID))
}

// DeleteBackupJobName is the name of the Job that deletes a backup.
func DeleteBackupJobName(backupID model.BackupId) string {
	return ServiceJobName(JobOpDeleteBackup, string(backupID))
}

// BackupStatusFromJob maps a Job snapshot to the backup status contract.
func BackupStatusFromJob(s JobState) model.BackupStatus {
	status := model.BackupStatus{Exists: s.Phase == JobSucceeded}
	if s.Phase == JobFailed {
		status.Error = s.Reason
	}
	return status
}
