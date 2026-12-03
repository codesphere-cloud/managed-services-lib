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
	"github.com/codesphere-cloud/managed-services-lib/model"
)

var _ = Describe("Service job core", func() {
	Describe("ServiceJobSpec", func() {
		It("names the job <operation>-<key> and always stamps the service label", func() {
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: "something",
				MsID:      "svc-42",
				Key:       "svc-42",
				Image:     "something:1",
			})

			Expect(spec.Name).To(Equal("something-svc-42"))
			Expect(spec.Name).To(Equal(kube.ServiceJobName("something", "svc-42")))
			Expect(spec.Labels).To(HaveKeyWithValue(model.ServiceIDLabel, "svc-42"))
		})

		It("auto-stamps the key label for operations that have one", func() {
			// Backup-family operations stamp the backup identity label from Key...
			for _, op := range []string{kube.JobOpBackup, kube.JobOpDeleteBackup} {
				spec := kube.ServiceJobSpec(kube.ServiceJob{Operation: op, MsID: "svc-42", Key: "bkp-7"})
				Expect(spec.Labels).To(HaveKeyWithValue(model.BackupIDLabel, "bkp-7"))
			}

			// ...operations without a registered label (restore, custom) do not.
			for _, op := range []string{kube.JobOpRestore, "custom"} {
				spec := kube.ServiceJobSpec(kube.ServiceJob{Operation: op, MsID: "svc-42", Key: "svc-42"})
				Expect(spec.Labels).NotTo(HaveKey(model.BackupIDLabel))
			}
		})

		It("lets caller labels ride along but never override identity labels", func() {
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7",
				Labels: map[string]string{
					"custom":             "yes",
					model.ServiceIDLabel: "hijack",
					model.BackupIDLabel:  "hijack",
				},
			})

			Expect(spec.Labels).To(HaveKeyWithValue("custom", "yes"))
			Expect(spec.Labels).To(HaveKeyWithValue(model.ServiceIDLabel, "svc-42"))
			Expect(spec.Labels).To(HaveKeyWithValue(model.BackupIDLabel, "bkp-7"))
		})

		It("stamps the sanitized service name when set", func() {
			name := "My Service"
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7", MsName: &name,
			})

			Expect(spec.Labels).To(HaveKeyWithValue(model.NameLabel, "My-Service"))
		})

		It("omits the name label when the name is unset or has no usable characters", func() {
			empty := "___"
			for _, name := range []*string{nil, &empty} {
				spec := kube.ServiceJobSpec(kube.ServiceJob{
					Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7", MsName: name,
				})
				Expect(spec.Labels).NotTo(HaveKey(model.NameLabel))

				// A caller-set name label is dropped too, not kept as a fallback.
				spec = kube.ServiceJobSpec(kube.ServiceJob{
					Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7", MsName: name,
					Labels: map[string]string{model.NameLabel: "hijack"},
				})
				Expect(spec.Labels).NotTo(HaveKey(model.NameLabel))
			}
		})

		It("does not let caller labels override the name label", func() {
			name := "my-service"
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7", MsName: &name,
				Labels: map[string]string{model.NameLabel: "hijack"},
			})

			Expect(spec.Labels).To(HaveKeyWithValue(model.NameLabel, "my-service"))
		})

		It("passes image pull secrets through", func() {
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7",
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
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7",
				Resources: res,
			})
			Expect(spec.Resources).To(Equal(res))
		})

		It("leaves resources unset if not specified", func() {
			spec := kube.ServiceJobSpec(kube.ServiceJob{
				Operation: kube.JobOpBackup, MsID: "svc-42", Key: "bkp-7",
			})
			Expect(spec.Resources.Requests).To(BeEmpty())
			Expect(spec.Resources.Limits).To(BeEmpty())
		})
	})

	Describe("OperationStatusFromJob", func() {
		started := time.Date(2026, 7, 17, 10, 0, 0, 0, time.UTC)
		finished := time.Date(2026, 7, 17, 10, 5, 0, 0, time.UTC)

		It("maps a running job", func() {
			s := kube.OperationStatusFromJob(kube.JobState{Phase: kube.JobRunning, StartedAt: &started})
			Expect(s.Phase).To(Equal(kube.OperationPhaseRunning))
			Expect(s.StartedAt).To(Equal("2026-07-17T10:00:00Z"))
			Expect(s.Error).To(BeEmpty())
		})

		It("maps a succeeded job with timestamps", func() {
			s := kube.OperationStatusFromJob(kube.JobState{
				Phase: kube.JobSucceeded, StartedAt: &started, FinishedAt: &finished,
			})
			Expect(s.Phase).To(Equal(kube.OperationPhaseCompleted))
			Expect(s.CompletedAt).To(Equal("2026-07-17T10:05:00Z"))
		})

		It("maps a failed job, carrying the reason into Error", func() {
			s := kube.OperationStatusFromJob(kube.JobState{Phase: kube.JobFailed, Reason: "boom"})
			Expect(s.Phase).To(Equal(kube.OperationPhaseFailed))
			Expect(s.Error).To(Equal("boom"))
		})

		It("maps pending and not-found to pending", func() {
			Expect(kube.OperationStatusFromJob(kube.JobState{Phase: kube.JobPending}).Phase).
				To(Equal(kube.OperationPhasePending))
			Expect(kube.OperationStatusFromJob(kube.JobState{Phase: kube.JobNotFound}).Phase).
				To(Equal(kube.OperationPhasePending))
		})
	})
})
