// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/codesphere-cloud/managed-services-lib/kube"
)

const jobUID = "job-uid-123"

// jobWithStatus builds the s3-backup-x Job carrying the given status.
func jobWithStatus(status batchv1.JobStatus) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "s3-backup-x", Namespace: "jobs-ns", UID: jobUID},
		Status:     status,
	}
}

// failedJob is a Job that exhausted its retries.
func failedJob() *batchv1.Job {
	return jobWithStatus(batchv1.JobStatus{Conditions: []batchv1.JobCondition{{
		Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Message: "BackoffLimitExceeded",
	}}})
}

// jobPod builds a pod of the s3-backup-x Job created age after a fixed
// reference point, so tests can order attempts independently of the pod names.
func jobPod(name string, age time.Duration) *corev1.Pod {
	base := metav1.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name:              name,
		Namespace:         "jobs-ns",
		Labels:            map[string]string{"job-name": "s3-backup-x"},
		CreationTimestamp: metav1.NewTime(base.Add(age)),
	}}
}

// podLogs serves the "job" container logs of the named pods; a pod without an
// entry answers with an error.
func podLogs(logs map[string]string) corev1client.PodsGetter {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer GinkgoRecover()
		Expect(r.URL.Query().Get("container")).To(Equal("job"))
		Expect(r.URL.Query().Get("tailLines")).To(Equal("20"))
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/jobs-ns/pods/"), "/log")
		l, ok := logs[name]
		if !ok {
			http.Error(w, "container job is waiting to start: ImagePullBackOff", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(l))
	}))
	DeferCleanup(srv.Close)
	pods, err := corev1client.NewForConfig(&rest.Config{Host: srv.URL})
	Expect(err).NotTo(HaveOccurred())
	return pods
}

var _ = Describe("JobRunner", func() {
	var (
		ctx    context.Context
		logs   map[string]string
		calls  []string
		k8s    ctrlclient.Client
		runner kube.JobRunner
		spec   kube.JobSpec
		// jobDeleteOpts records the options of the last Job delete.
		jobDeleteOpts ctrlclient.DeleteOptions
	)
	key := ctrlclient.ObjectKey{Namespace: "jobs-ns", Name: "s3-backup-x"}

	// build sets up the clients with objs in the cluster and logs served.
	build := func(objs ...ctrlclient.Object) {
		k8s = ctrlclient.WithFieldOwner(fake.NewClientBuilder().WithObjects(objs...).WithInterceptorFuncs(interceptor.Funcs{
			Create: func(ctx context.Context, c ctrlclient.WithWatch, obj ctrlclient.Object, opts ...ctrlclient.CreateOption) error {
				calls = append(calls, "create "+kind(c, obj))
				if _, ok := obj.(*batchv1.Job); ok {
					obj.SetUID(jobUID) // the fake client sets none
				}
				return c.Create(ctx, obj, opts...)
			},
			Delete: func(ctx context.Context, c ctrlclient.WithWatch, obj ctrlclient.Object, opts ...ctrlclient.DeleteOption) error {
				calls = append(calls, "delete "+kind(c, obj))
				if _, ok := obj.(*batchv1.Job); ok {
					jobDeleteOpts = ctrlclient.DeleteOptions{}
					jobDeleteOpts.ApplyOptions(opts)
				}
				return c.Delete(ctx, obj, opts...)
			},
			Apply: func(ctx context.Context, c ctrlclient.WithWatch, obj runtime.ApplyConfiguration, opts ...ctrlclient.ApplyOption) error {
				calls = append(calls, "apply "+strings.ToLower(*obj.(interface{ GetKind() *string }).GetKind()))
				return c.Apply(ctx, obj, opts...)
			},
		}).Build(), "ms-test")
		runner = kube.NewJobRunner(k8s, podLogs(logs))
	}

	BeforeEach(func() {
		ctx = context.Background()
		logs = nil
		calls = nil
		spec = kube.JobSpec{
			Name:    "s3-backup-x",
			Image:   "job-image:1",
			Command: []string{"/app/backup-job"},
			Labels:  map[string]string{"backup-id": "x"},
			Env:     map[string]string{"BACKUP_ID": "x"},
			Secrets: map[string]string{"STORE_SECRET_KEY": "sk"},
		}
		build()
	})

	getJob := func() *batchv1.Job {
		job := &batchv1.Job{}
		Expect(k8s.Get(ctx, key, job)).To(Succeed())
		return job
	}
	getSecret := func() *corev1.Secret {
		secret := &corev1.Secret{}
		Expect(k8s.Get(ctx, key, secret)).To(Succeed())
		return secret
	}

	Describe("Run", func() {
		It("creates the job with the right container, env and limits, then applies its secret", func() {
			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			Expect(calls).To(Equal([]string{"create job", "apply secret"}))

			job := getJob()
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

			Expect(getSecret().Data).To(HaveKeyWithValue("STORE_SECRET_KEY", []byte("sk")))
		})

		It("sets image pull secrets on the pod when provided", func() {
			spec.ImagePullSecrets = []string{"regcred", "other"}

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())

			Expect(getJob().Spec.Template.Spec.ImagePullSecrets).
				To(Equal([]corev1.LocalObjectReference{{Name: "regcred"}, {Name: "other"}}))
		})

		It("owns the secret by the job, so it is deleted with it", func() {
			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())

			owners := getSecret().OwnerReferences
			Expect(owners).To(HaveLen(1))
			Expect(owners[0].APIVersion).To(Equal("batch/v1"))
			Expect(owners[0].Kind).To(Equal("Job"))
			Expect(owners[0].Name).To(Equal("s3-backup-x"))
			Expect(string(owners[0].UID)).To(Equal(jobUID))
			// Setting it can require extra permissions on the Job.
			Expect(owners[0].BlockOwnerDeletion).To(BeNil())
		})

		It("leaves an existing job alone and brings its secret up to date", func() {
			existing := jobWithStatus(batchv1.JobStatus{Active: 1})
			existing.Spec.Template.Spec.Containers = []corev1.Container{{Name: "job", Image: "old-image:1"}}
			build(existing, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "s3-backup-x", Namespace: "jobs-ns"},
				Data:       map[string][]byte{"STORE_SECRET_KEY": []byte("stale")},
			})

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())

			Expect(getJob().Spec.Template.Spec.Containers[0].Image).To(Equal("old-image:1"))
			secret := getSecret()
			Expect(secret.Data).To(HaveKeyWithValue("STORE_SECRET_KEY", []byte("sk")))
			Expect(secret.OwnerReferences).To(ConsistOf(HaveField("UID", BeEquivalentTo(jobUID))))
		})

		Context("when a re-dispatch changes the secret keys", func() {
			BeforeEach(func() {
				spec.Secrets = map[string]string{"STORE_SECRET_KEY": "sk", "OLD_KEY": "old"}
				Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			})

			It("rejects a removed key and keeps the secret", func() {
				spec.Secrets = map[string]string{"STORE_SECRET_KEY": "new"}

				Expect(runner.Run(ctx, "jobs-ns", spec)).To(MatchError(ContainSubstring("OLD_KEY")))
				Expect(getSecret().Data).To(Equal(map[string][]byte{
					"STORE_SECRET_KEY": []byte("sk"), "OLD_KEY": []byte("old"),
				}))
			})

			It("accepts an added key", func() {
				spec.Secrets["NEW_KEY"] = "new"

				Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			})

			It("accepts a removed key once the job is finished", func() {
				job := getJob()
				job.Status = failedJob().Status
				Expect(k8s.Status().Update(ctx, job)).To(Succeed())
				delete(spec.Secrets, "OLD_KEY")

				Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			})
		})

		It("leaves an existing job without secrets alone", func() {
			build(jobWithStatus(batchv1.JobStatus{Active: 1}))
			spec.Secrets = nil

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			Expect(calls).To(Equal([]string{"create job"}))
		})

		It("creates no secret when the spec has none", func() {
			spec.Secrets = nil

			Expect(runner.Run(ctx, "jobs-ns", spec)).To(Succeed())
			Expect(calls).To(Equal([]string{"create job"}))
		})
	})

	Describe("State", func() {
		DescribeTable("reports the phase of the job",
			func(status batchv1.JobStatus, phase kube.JobPhase) {
				build(jobWithStatus(status))

				st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
				Expect(err).NotTo(HaveOccurred())
				Expect(st.Phase).To(Equal(phase))
			},
			Entry("succeeded", batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			}, kube.JobSucceeded),
			Entry("running", batchv1.JobStatus{Active: 1}, kube.JobRunning),
			Entry("freshly created", batchv1.JobStatus{}, kube.JobPending),
		)

		It("reports when a succeeded job finished", func() {
			done := metav1.Now()
			build(jobWithStatus(batchv1.JobStatus{
				CompletionTime: &done,
				Conditions:     []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			}))

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.FinishedAt).NotTo(BeNil())
		})

		It("enriches the reason of a failed job with the pod logs", func() {
			logs = map[string]string{"s3-backup-x-abc": "connection refused"}
			build(failedJob(), jobPod("s3-backup-x-abc", 0))

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobFailed))
			Expect(st.Reason).To(Equal("BackoffLimitExceeded: connection refused"))
		})

		It("takes the logs of the newest attempt, not the last pod in name order", func() {
			logs = map[string]string{
				"s3-backup-x-aaa": "last attempt: bad credentials",
				"s3-backup-x-zzz": "first attempt",
			}
			build(failedJob(), jobPod("s3-backup-x-aaa", 3*time.Minute), jobPod("s3-backup-x-zzz", 1*time.Minute))

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Reason).To(Equal("BackoffLimitExceeded: last attempt: bad credentials"))
		})

		It("falls back to an earlier attempt when the newest pod has no logs", func() {
			logs = map[string]string{"s3-backup-x-old": "connection refused"}
			build(failedJob(), jobPod("s3-backup-x-old", 1*time.Minute), jobPod("s3-backup-x-new", 3*time.Minute))

			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Reason).To(Equal("BackoffLimitExceeded: connection refused"))
		})

		It("reports a missing job as not found", func() {
			st, err := runner.State(ctx, "jobs-ns", "s3-backup-x")
			Expect(err).NotTo(HaveOccurred())
			Expect(st.Phase).To(Equal(kube.JobNotFound))
		})
	})

	Describe("Delete", func() {
		It("deletes the job and its secret", func() {
			build(jobWithStatus(batchv1.JobStatus{}),
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s3-backup-x", Namespace: "jobs-ns"}})

			Expect(runner.Delete(ctx, "jobs-ns", "s3-backup-x")).To(Succeed())
			Expect(calls).To(Equal([]string{"delete job", "delete secret"}))
			Expect(apierrors.IsNotFound(k8s.Get(ctx, key, &batchv1.Job{}))).To(BeTrue())
			Expect(apierrors.IsNotFound(k8s.Get(ctx, key, &corev1.Secret{}))).To(BeTrue())
		})

		It("deletes the job's pods with it", func() {
			build(jobWithStatus(batchv1.JobStatus{}))

			Expect(runner.Delete(ctx, "jobs-ns", "s3-backup-x")).To(Succeed())
			Expect(jobDeleteOpts.PropagationPolicy).To(HaveValue(Equal(metav1.DeletePropagationBackground)))
		})

		It("tolerates a job and secret that do not exist", func() {
			Expect(runner.Delete(ctx, "jobs-ns", "s3-backup-x")).To(Succeed())
		})
	})

	Describe("Replace", func() {
		It("deletes the existing job before dispatching a fresh one", func() {
			build(failedJob())

			Expect(runner.Replace(ctx, "jobs-ns", spec)).To(Succeed())
			Expect(calls).To(Equal([]string{"delete job", "delete secret", "create job", "apply secret"}))
			Expect(getJob().Status.Conditions).To(BeEmpty())
		})
	})
})

func kind(c ctrlclient.Client, obj ctrlclient.Object) string {
	gvk, err := apiutil.GVKForObject(obj, c.Scheme())
	Expect(err).NotTo(HaveOccurred())
	return strings.ToLower(gvk.Kind)
}
