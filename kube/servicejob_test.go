// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/codesphere-cloud/managed-services-lib/kube"
)

var _ = Describe("Service job core", func() {
	Describe("ServiceJob.Spec", func() {
		It("names the job <operation>-<key> and always stamps the service label", func() {
			spec := kube.ServiceJob{
				Operation: "something",
				MsID:      "svc-42",
				Key:       "svc-42",
			}.Spec(kube.JobSpec{
				Image: "something:1",
			})

			Expect(spec.Name).To(Equal("something-svc-42"))
			Expect(spec.Name).To(Equal(kube.ServiceJobName("something", "svc-42")))
			Expect(spec.Labels).To(HaveKeyWithValue(kube.ServiceIDLabel, "svc-42"))
		})

		It("auto-stamps the key label for operations that have one", func() {
			// Backup-family operations stamp the backup identity label from Key...
			for _, op := range []string{kube.JobOpBackup, kube.JobOpDeleteBackup} {
				spec := kube.ServiceJob{Operation: op, MsID: "svc-42", Key: "bkp-7"}.Spec(kube.JobSpec{})
				Expect(spec.Labels).To(HaveKeyWithValue(kube.BackupIDLabel, "bkp-7"))
			}

			// ...operations without a registered label (restore, custom) do not.
			for _, op := range []string{kube.JobOpRestore, "custom"} {
				spec := kube.ServiceJob{Operation: op, MsID: "svc-42", Key: "svc-42"}.Spec(kube.JobSpec{})
				Expect(spec.Labels).NotTo(HaveKey(kube.BackupIDLabel))
			}
		})

		It("lets caller labels ride along but never override identity labels", func() {
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
			}.Spec(kube.JobSpec{
				Labels: map[string]string{
					"custom":            "yes",
					kube.ServiceIDLabel: "hijack",
					kube.BackupIDLabel:  "hijack",
				},
			})

			Expect(spec.Labels).To(HaveKeyWithValue("custom", "yes"))
			Expect(spec.Labels).To(HaveKeyWithValue(kube.ServiceIDLabel, "svc-42"))
			Expect(spec.Labels).To(HaveKeyWithValue(kube.BackupIDLabel, "bkp-7"))
		})

		It("stamps the sanitized service name when set", func() {
			name := "My Service"
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
				MsName:    &name,
			}.Spec(kube.JobSpec{})

			Expect(spec.Labels).To(HaveKeyWithValue(kube.NameLabel, "My-Service"))
		})

		It("omits the name label when the name is unset or has no usable characters", func() {
			empty := "___"
			for _, name := range []*string{nil, &empty} {
				spec := kube.ServiceJob{
					Operation: kube.JobOpBackup,
					MsID:      "svc-42",
					Key:       "bkp-7",
					MsName:    name,
				}.Spec(kube.JobSpec{})
				Expect(spec.Labels).NotTo(HaveKey(kube.NameLabel))

				// A caller-set name label is dropped too, not kept as a fallback.
				spec = kube.ServiceJob{
					Operation: kube.JobOpBackup,
					MsID:      "svc-42",
					Key:       "bkp-7",
					MsName:    name,
				}.Spec(kube.JobSpec{
					Labels: map[string]string{kube.NameLabel: "hijack"},
				})
				Expect(spec.Labels).NotTo(HaveKey(kube.NameLabel))
			}
		})

		It("does not let caller labels override the name label", func() {
			name := "my-service"
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
				MsName:    &name,
			}.Spec(kube.JobSpec{
				Labels: map[string]string{kube.NameLabel: "hijack"},
			})

			Expect(spec.Labels).To(HaveKeyWithValue(kube.NameLabel, "my-service"))
		})

		It("passes image pull secrets through", func() {
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
			}.Spec(kube.JobSpec{
				ImagePullSecrets: []string{"regcred"},
			})
			Expect(spec.ImagePullSecrets).To(Equal([]string{"regcred"}))
		})

		It("passes container resources through", func() {
			res := corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("200m"),
					corev1.ResourceMemory: resource.MustParse("256Mi"),
				},
				Limits: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("1"),
					corev1.ResourceMemory: resource.MustParse("512Mi"),
				},
			}
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
			}.Spec(kube.JobSpec{
				Resources: res,
			})
			Expect(spec.Resources).To(Equal(res))
		})

		It("passes the rest of the spec through", func() {
			backoff := int32(0)
			spec := kube.ServiceJob{Operation: kube.JobOpRestore, MsID: "svc-42", Key: "svc-42"}.Spec(kube.JobSpec{
				Name:         "ignored",
				Args:         []string{"--full"},
				Timeout:      2 * time.Hour,
				TTL:          time.Minute,
				BackoffLimit: &backoff,
			})

			Expect(spec.Name).To(Equal("restore-svc-42"))
			Expect(spec.Args).To(Equal([]string{"--full"}))
			Expect(spec.Timeout).To(Equal(2 * time.Hour))
			Expect(spec.TTL).To(Equal(time.Minute))
			Expect(spec.BackoffLimit).To(Equal(&backoff))
		})

		It("leaves resources unset if not specified", func() {
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
			}.Spec(kube.JobSpec{})
			Expect(spec.Resources.Requests).To(BeEmpty())
			Expect(spec.Resources.Limits).To(BeEmpty())
		})
	})
})

var _ = Describe("Backup job helpers", func() {
	Describe("Job names", func() {
		It("names the take- and delete-backup jobs by backup ID, distinctly", func() {
			Expect(kube.BackupJobName("bkp-7")).To(Equal("backup-bkp-7"))
			Expect(kube.DeleteBackupJobName("bkp-7")).To(Equal("delete-backup-bkp-7"))
			Expect(kube.BackupJobName("bkp-7")).NotTo(Equal(kube.DeleteBackupJobName("bkp-7")))
		})

		It("agrees with the name a ServiceJob of that operation produces", func() {
			spec := kube.ServiceJob{
				Operation: kube.JobOpBackup,
				MsID:      "svc-42",
				Key:       "bkp-7",
			}.Spec(kube.JobSpec{})
			Expect(spec.Name).To(Equal(kube.BackupJobName("bkp-7")))
			// The backup operation auto-stamps the backup identity label.
			Expect(spec.Labels).To(HaveKeyWithValue(kube.ServiceIDLabel, "svc-42"))
			Expect(spec.Labels).To(HaveKeyWithValue(kube.BackupIDLabel, "bkp-7"))
		})
	})

	Describe("BackupStatusFromJob", func() {
		It("reports a succeeded job as existing, with no error", func() {
			s := kube.BackupStatusFromJob(kube.JobState{Phase: kube.JobSucceeded})
			Expect(s.Exists).To(BeTrue())
			Expect(s.Error).To(BeEmpty())
		})

		It("reports a failed job as not existing, carrying the reason into Error", func() {
			s := kube.BackupStatusFromJob(kube.JobState{Phase: kube.JobFailed, Reason: "boom"})
			Expect(s.Exists).To(BeFalse())
			Expect(s.Error).To(Equal("boom"))
		})

		It("reports running, pending and not-found jobs as not existing, no error", func() {
			for _, phase := range []kube.JobPhase{kube.JobRunning, kube.JobPending, kube.JobNotFound} {
				s := kube.BackupStatusFromJob(kube.JobState{Phase: phase})
				Expect(s.Exists).To(BeFalse())
				Expect(s.Error).To(BeEmpty())
			}
		})
	})
})
