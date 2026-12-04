// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/codesphere-cloud/managed-services-lib/kube"
)

func runningJob(name, namespace string) *batchv1.Job {
	start := metav1.Now()
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Status:     batchv1.JobStatus{Active: 1, StartTime: &start},
	}
}

// This suite is a worked example of how a provider dispatches detached work:
// build the spec with ServiceJob (which applies the naming + label conventions),
// then Run/State/Delete it through a kube.JobRunner. It covers the
// three operations a provider actually runs as Jobs — take backup, delete
// backup, and restore-on-create — plus polling and cleanup.
var _ = Describe("Dispatching operations with ServiceJob + JobRunner", func() {
	const namespace = "rg-7" // kube.NamespaceForTeam(7)

	var (
		ctx    context.Context
		k8s    ctrlclient.Client
		runner kube.JobRunner
	)

	BeforeEach(func() {
		ctx = context.Background()
		k8s = ctrlclient.WithFieldOwner(fake.NewClientBuilder().Build(), "ms-test")
		runner = kube.NewJobRunner(k8s, k8sfake.NewClientset().CoreV1())
	})

	// getJob returns the Job that reached the cluster.
	getJob := func(name string) *batchv1.Job {
		job := &batchv1.Job{}
		Expect(k8s.Get(ctx, ctrlclient.ObjectKey{Namespace: namespace, Name: name}, job)).To(Succeed())
		return job
	}

	It("TakeBackup: dispatches backup-<backupID>, labelled by service and backup", func() {
		spec := kube.ServiceJob{
			Operation: kube.JobOpBackup,
			MsID:      "svc-42",
			Key:       "bkp-7", // the backup ID
		}.Spec(kube.JobSpec{
			Image:   "backup-image:1",
			Command: []string{"/backup"},
			Env:     map[string]string{"BACKUP_STORE_ENDPOINT_URL": "https://s3.example.com"},
			Secrets: map[string]string{"BACKUP_STORE_SECRET_KEY": "shh"},
			Labels:  map[string]string{kube.TeamIDLabel: "7"},
		})
		Expect(runner.Run(ctx, namespace, spec)).To(Succeed())

		created := getJob("backup-bkp-7")
		Expect(created.GetLabels()).To(HaveKeyWithValue(kube.ServiceIDLabel, "svc-42"))
		Expect(created.GetLabels()).To(HaveKeyWithValue(kube.BackupIDLabel, "bkp-7"))
		Expect(created.GetLabels()).To(HaveKeyWithValue(kube.TeamIDLabel, "7"))
	})

	It("DeleteBackup: dispatches delete-backup-<backupID> with the same backup identity", func() {
		spec := kube.ServiceJob{
			Operation: kube.JobOpDeleteBackup,
			MsID:      "svc-42",
			Key:       "bkp-7",
		}.Spec(kube.JobSpec{
			Image:   "backup-image:1",
			Command: []string{"/delete-backup"},
			Secrets: map[string]string{"BACKUP_STORE_SECRET_KEY": "shh"},
		})
		Expect(runner.Run(ctx, namespace, spec)).To(Succeed())

		created := getJob("delete-backup-bkp-7")
		Expect(created.GetName()).NotTo(Equal(kube.BackupJobName("bkp-7"))) // distinct from take-backup
		Expect(created.GetLabels()).To(HaveKeyWithValue(kube.ServiceIDLabel, "svc-42"))
		Expect(created.GetLabels()).To(HaveKeyWithValue(kube.BackupIDLabel, "bkp-7"))
	})

	It("Restore-on-create: dispatches restore-<msID>, keyed on the service", func() {
		// A provider's Create(params) builds this when params.recoverFrom is set.
		spec := kube.ServiceJob{
			Operation: kube.JobOpRestore,
			MsID:      "svc-42",
			Key:       "svc-42", // whole-service op: keyed on the service, not a backup
		}.Spec(kube.JobSpec{
			Image:   "restore-image:1",
			Command: []string{"/restore"},
			Env:     map[string]string{"SOURCE_BACKUP_ID": "bkp-7"},
			Secrets: map[string]string{"SOURCE_SECRET_KEY": "shh"},
		})
		Expect(runner.Run(ctx, namespace, spec)).To(Succeed())

		created := getJob("restore-svc-42")
		Expect(created.GetLabels()).To(HaveKeyWithValue(kube.ServiceIDLabel, "svc-42"))
		// Restore is not backup-scoped, so it carries no backup-id label.
		Expect(created.GetLabels()).NotTo(HaveKey(kube.BackupIDLabel))
	})

	It("GetBackupStatus: polls the backup job and maps it to the contract status", func() {
		Expect(k8s.Create(ctx, runningJob("backup-bkp-7", namespace))).To(Succeed())

		st, err := runner.State(ctx, namespace, kube.BackupJobName("bkp-7"))
		Expect(err).NotTo(HaveOccurred())
		// A still-running backup does not yet exist.
		Expect(kube.BackupStatusFromJob(st).Exists).To(BeFalse())
	})

	It("DeleteBackup cleanup: removes the backup job and its owned secret", func() {
		meta := metav1.ObjectMeta{Name: "backup-bkp-7", Namespace: namespace}
		Expect(k8s.Create(ctx, &batchv1.Job{ObjectMeta: meta})).To(Succeed())
		Expect(k8s.Create(ctx, &corev1.Secret{ObjectMeta: meta})).To(Succeed())

		Expect(runner.Delete(ctx, namespace, kube.BackupJobName("bkp-7"))).To(Succeed())

		var jobs batchv1.JobList
		var secrets corev1.SecretList
		Expect(k8s.List(ctx, &jobs)).To(Succeed())
		Expect(k8s.List(ctx, &secrets)).To(Succeed())
		Expect(jobs.Items).To(BeEmpty())
		Expect(secrets.Items).To(BeEmpty())
	})
})
