// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/kube"
	"github.com/codesphere-cloud/managed-services-lib/kube/mocks"
	"github.com/codesphere-cloud/managed-services-lib/model"
)

func toUnstructured(obj interface{}) *unstructured.Unstructured {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	Expect(err).NotTo(HaveOccurred())
	return &unstructured.Unstructured{Object: m}
}

func jobFrom(u *unstructured.Unstructured) batchv1.Job {
	var job batchv1.Job
	Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &job)).To(Succeed())
	return job
}

// jobWithStatus builds the Job carrying the given status, as GetJob would return.
func jobWithStatus(status batchv1.JobStatus) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "s3-backup-x", Namespace: "jobs-ns"},
		Status:     status,
	}
}

// pod builds a Job pod created age after a fixed reference point, so tests can
// order attempts independently of the pod names.
func pod(name string, age time.Duration) corev1.Pod {
	base := metav1.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	return corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name:              name,
		CreationTimestamp: metav1.NewTime(base.Add(age)),
	}}
}

var _ = Describe("JobRunner", func() {
	var (
		ctx    context.Context
		k8s    *mocks.MockKubernetesClient
		runner kube.JobRunner
		spec   kube.JobSpec
	)

	BeforeEach(func() {
		ctx = context.Background()
		k8s = new(mocks.MockKubernetesClient)
		runner = kube.NewJobRunner(k8s)
		spec = kube.JobSpec{
			Name:    "s3-backup-x",
			Image:   "job-image:1",
			Command: []string{"/app/backup-job"},
			Labels:  map[string]string{"backup-id": "x"},
			Env:     map[string]string{"BACKUP_ID": "x"},
			Secrets: map[string]string{"STORE_SECRET_KEY": "sk"},
		}
	})

	AfterEach(func() { k8s.AssertExpectations(GinkgoT()) })

	Describe("Run", func() {
		It("creates the secret, then the job with the right container, env and limits", func() {
			var createdJob *unstructured.Unstructured
			var createdSecret *corev1.Secret
			created := toUnstructured(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.Name}})
			created.SetUID("job-uid-123")

			k8s.On("CreateSecret", mock.Anything, "jobs-ns", mock.Anything).
				Run(func(a mock.Arguments) { createdSecret = a.Get(2).(*corev1.Secret) }).
				Return(&corev1.Secret{}, nil)
			k8s.On("Create", mock.Anything, model.JobAPI, "jobs-ns", mock.Anything).
				Run(func(a mock.Arguments) { createdJob = a.Get(3).(*unstructured.Unstructured) }).
				Return(created, nil)
			k8s.On("Patch", mock.Anything, mock.Anything, mock.Anything).Return(nil)

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())

			job := jobFrom(createdJob)
			Expect(job.Namespace).To(Equal("jobs-ns"))
			Expect(*job.Spec.BackoffLimit).To(Equal(int32(3)))
			Expect(*job.Spec.TTLSecondsAfterFinished).To(Equal(int32(3600)))
			Expect(*job.Spec.ActiveDeadlineSeconds).To(Equal(int64(6 * 60 * 60)))

			c := job.Spec.Template.Spec.Containers[0]
			Expect(c.Image).To(Equal("job-image:1"))
			Expect(c.Command).To(Equal([]string{"/app/backup-job"}))
			Expect(job.Spec.Template.Spec.RestartPolicy).To(Equal(corev1.RestartPolicyNever))
			// No pull secrets requested -> left unset.
			Expect(job.Spec.Template.Spec.ImagePullSecrets).To(BeNil())

			env := map[string]corev1.EnvVar{}
			for _, e := range c.Env {
				env[e.Name] = e
			}
			Expect(env["BACKUP_ID"].Value).To(Equal("x"))
			Expect(env["STORE_SECRET_KEY"].Value).To(BeEmpty())
			Expect(env["STORE_SECRET_KEY"].ValueFrom.SecretKeyRef.Name).To(Equal("s3-backup-x"))
			Expect(env["STORE_SECRET_KEY"].ValueFrom.SecretKeyRef.Key).To(Equal("STORE_SECRET_KEY"))

			Expect(createdSecret.Name).To(Equal("s3-backup-x"))
			Expect(createdSecret.StringData).To(HaveKeyWithValue("STORE_SECRET_KEY", "sk"))
		})

		It("sets image pull secrets on the pod when provided", func() {
			spec.ImagePullSecrets = []string{"regcred", "other"}
			var createdJob *unstructured.Unstructured
			created := toUnstructured(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.Name}})
			created.SetUID("job-uid-123")

			k8s.On("CreateSecret", mock.Anything, "jobs-ns", mock.Anything).Return(&corev1.Secret{}, nil)
			k8s.On("Create", mock.Anything, model.JobAPI, "jobs-ns", mock.Anything).
				Run(func(a mock.Arguments) { createdJob = a.Get(3).(*unstructured.Unstructured) }).
				Return(created, nil)
			k8s.On("Patch", mock.Anything, mock.Anything, mock.Anything).Return(nil)

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())

			Expect(jobFrom(createdJob).Spec.Template.Spec.ImagePullSecrets).
				To(Equal([]corev1.LocalObjectReference{{Name: "regcred"}, {Name: "other"}}))
		})

		It("adopts the secret under the created job for garbage collection", func() {
			var ref model.ResourceRef
			var patches []model.K8sPatch
			created := toUnstructured(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.Name}})
			created.SetUID("job-uid-123")

			k8s.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything).Return(&corev1.Secret{}, nil)
			k8s.On("Create", mock.Anything, model.JobAPI, mock.Anything, mock.Anything).Return(created, nil)
			k8s.On("Patch", mock.Anything, mock.Anything, mock.Anything).
				Run(func(a mock.Arguments) {
					ref = a.Get(1).(model.ResourceRef)
					patches = a.Get(2).([]model.K8sPatch)
				}).Return(nil)

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())

			Expect(ref.APIResource).To(Equal(model.SecretAPI))
			Expect(ref.Name).To(Equal("s3-backup-x"))
			Expect(patches).To(HaveLen(1))
			owners := patches[0].Value.([]metav1.OwnerReference)
			Expect(owners[0].Kind).To(Equal("Job"))
			Expect(string(owners[0].UID)).To(Equal("job-uid-123"))
		})

		It("is a no-op if the job already exists", func() {
			k8s.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything).Return(&corev1.Secret{}, nil)
			k8s.On("Create", mock.Anything, model.JobAPI, mock.Anything, mock.Anything).
				Return(nil, client.ErrResourceConflict)
			// No Patch: adoption is skipped when the job was not freshly created.

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			k8s.AssertNotCalled(GinkgoT(), "Patch", mock.Anything, mock.Anything, mock.Anything)
		})

		It("creates no secret when the spec has none", func() {
			spec.Secrets = nil
			created := toUnstructured(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.Name}})
			k8s.On("Create", mock.Anything, model.JobAPI, mock.Anything, mock.Anything).Return(created, nil)

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			k8s.AssertNotCalled(GinkgoT(), "CreateSecret", mock.Anything, mock.Anything, mock.Anything)
			k8s.AssertNotCalled(GinkgoT(), "Patch", mock.Anything, mock.Anything, mock.Anything)
		})
	})

	Describe("State", func() {
		It("reports a succeeded job", func() {
			done := metav1.Now()
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(jobWithStatus(batchv1.JobStatus{
				CompletionTime: &done,
				Conditions:     []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			}), nil)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobSucceeded))
			Expect(st.FinishedAt).NotTo(BeNil())
		})

		It("reports a running job", func() {
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(jobWithStatus(batchv1.JobStatus{
				Active: 1,
			}), nil)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobRunning))
		})

		It("reports a freshly created job as pending", func() {
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(jobWithStatus(batchv1.JobStatus{}), nil)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobPending))
		})

		It("reports a failed job, enriching the reason with pod logs", func() {
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(jobWithStatus(batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{
					Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Message: "BackoffLimitExceeded",
				}},
			}), nil)
			k8s.On("ListPods", mock.Anything, "jobs-ns", "job-name=s3-backup-x").
				Return([]corev1.Pod{pod("s3-backup-x-abc", 0)}, nil)
			k8s.On("GetPodLogs", mock.Anything, "jobs-ns", "s3-backup-x-abc", "job", int64(20)).
				Return("connection refused", nil)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobFailed))
			Expect(st.Reason).To(Equal("BackoffLimitExceeded: connection refused"))
		})

		It("takes the logs of the newest attempt, not the last pod in name order", func() {
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(jobWithStatus(batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{
					Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Message: "BackoffLimitExceeded",
				}},
			}), nil)
			k8s.On("ListPods", mock.Anything, "jobs-ns", "job-name=s3-backup-x").Return([]corev1.Pod{
				pod("s3-backup-x-aaa", 3*time.Minute),
				pod("s3-backup-x-zzz", 1*time.Minute),
			}, nil)

			k8s.On("GetPodLogs", mock.Anything, "jobs-ns", "s3-backup-x-aaa", "job", int64(20)).
				Return("last attempt: bad credentials", nil)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Reason).To(Equal("BackoffLimitExceeded: last attempt: bad credentials"))
		})

		It("falls back to an earlier attempt when the newest pod has no logs", func() {
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(jobWithStatus(batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{
					Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Message: "BackoffLimitExceeded",
				}},
			}), nil)
			k8s.On("ListPods", mock.Anything, "jobs-ns", "job-name=s3-backup-x").Return([]corev1.Pod{
				pod("s3-backup-x-old", 1*time.Minute),
				pod("s3-backup-x-new", 3*time.Minute),
			}, nil)
			k8s.On("GetPodLogs", mock.Anything, "jobs-ns", "s3-backup-x-new", "job", int64(20)).
				Return("", errors.New("container job is waiting to start: ImagePullBackOff"))
			k8s.On("GetPodLogs", mock.Anything, "jobs-ns", "s3-backup-x-old", "job", int64(20)).
				Return("connection refused", nil)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Reason).To(Equal("BackoffLimitExceeded: connection refused"))
		})

		It("reports a missing job as not found", func() {
			k8s.On("GetJob", mock.Anything, "jobs-ns", "s3-backup-x").Return(nil, client.ErrResourceNotFound)

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobNotFound))
		})
	})

	Describe("Delete", func() {
		It("deletes the job and its secret", func() {
			var deletedJob bool
			var deletedSecret string
			k8s.On("Delete", mock.Anything, mock.MatchedBy(func(r model.ResourceRef) bool {
				return r.APIResource == model.JobAPI
			})).Run(func(mock.Arguments) { deletedJob = true }).Return(nil)
			k8s.On("DeleteSecret", mock.Anything, "jobs-ns", mock.Anything).
				Run(func(a mock.Arguments) { deletedSecret = a.Get(2).(string) }).Return(nil)

			Expect(runner.Delete(ctx, "jobs-ns", "s3-backup-x")).To(Succeed())
			Expect(deletedJob).To(BeTrue())
			Expect(deletedSecret).To(Equal("s3-backup-x"))
		})

		It("tolerates a job and secret that do not exist", func() {
			k8s.On("Delete", mock.Anything, mock.Anything).Return(client.ErrResourceNotFound)
			k8s.On("DeleteSecret", mock.Anything, mock.Anything, mock.Anything).Return(client.ErrResourceNotFound)

			Expect(runner.Delete(ctx, "jobs-ns", "s3-backup-x")).To(Succeed())
		})
	})

	Describe("Replace", func() {
		It("deletes the existing job before dispatching a fresh one", func() {
			calls := []string{}
			k8s.On("Delete", mock.Anything, mock.Anything).
				Run(func(mock.Arguments) { calls = append(calls, "delete-job") }).Return(nil)
			k8s.On("DeleteSecret", mock.Anything, mock.Anything, mock.Anything).
				Run(func(mock.Arguments) { calls = append(calls, "delete-secret") }).Return(nil)
			k8s.On("CreateSecret", mock.Anything, mock.Anything, mock.Anything).
				Run(func(mock.Arguments) { calls = append(calls, "create-secret") }).Return(&corev1.Secret{}, nil)
			created := toUnstructured(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.Name}})
			k8s.On("Create", mock.Anything, model.JobAPI, mock.Anything, mock.Anything).
				Run(func(mock.Arguments) { calls = append(calls, "create-job") }).Return(created, nil)
			k8s.On("Patch", mock.Anything, mock.Anything, mock.Anything).Return(nil)

			Expect(runner.Replace(ctx, "jobs-ns", spec)).To(Succeed())
			Expect(calls).To(Equal([]string{"delete-job", "delete-secret", "create-secret", "create-job"}))
		})
	})
})
