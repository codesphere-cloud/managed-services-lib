// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"github.com/codesphere-cloud/managed-services-lib/model"
)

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
