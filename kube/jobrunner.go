// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

// Defaults applied to a JobSpec when the corresponding field is left zero. A
// backup job runs detached and must not run forever, so a bounded deadline is
// always set; a modest TTL keeps a finished Job around long enough for a status
// poll to observe the outcome before garbage collection.
const (
	DefaultJobTimeout      = 6 * time.Hour
	DefaultJobTTL          = 1 * time.Hour
	DefaultJobBackoffLimit = int32(3)

	// jobContainerName is the single container every dispatched Job runs. State
	// reads logs from this container to explain failures.
	jobContainerName = "job"

	// failureLogTailLines bounds how much of a failed pod's log is folded into
	// the reported failure reason.
	failureLogTailLines int64 = 20
)

// JobPhase is the coarse lifecycle state of a dispatched Job, derived from its
// status. It maps cleanly onto higher-level phase models (e.g. a backup phase).
type JobPhase string

const (
	// JobNotFound means no Job of that name exists — never dispatched, or already
	// garbage-collected after its TTL.
	JobNotFound JobPhase = "not_found"
	// JobPending means the Job exists but no pod is running yet.
	JobPending JobPhase = "pending"
	// JobRunning means at least one pod is active.
	JobRunning JobPhase = "running"
	// JobSucceeded means the Job completed successfully.
	JobSucceeded JobPhase = "succeeded"
	// JobFailed means the Job exhausted its retries or hit its deadline.
	JobFailed JobPhase = "failed"
)

// JobState is a point-in-time snapshot of a Job, shaped for a polling caller.
type JobState struct {
	// Phase is the coarse lifecycle state.
	Phase JobPhase
	// StartedAt is when the Job first started a pod, if it has.
	StartedAt *time.Time
	// FinishedAt is when the Job reached a terminal phase, if it has.
	FinishedAt *time.Time
	// Reason explains a JobFailed phase: the failure condition message enriched,
	// when available, with the tail of the failed pod's logs. Empty otherwise.
	Reason string
}

// JobSpec describes a one-shot Job to dispatch. Name is both the Job (and
// credentials Secret) name and the idempotency key: re-dispatching while a Job
// of the same name exists is a no-op rather than a duplicate.
type JobSpec struct {
	// Name is the Job/Secret name and idempotency key.
	Name string
	// Image is the container image the Job runs.
	Image string
	// Command overrides the image entrypoint.
	Command []string
	// Args are the container arguments.
	Args []string
	// Env holds plain (non-secret) environment variables.
	Env map[string]string
	// Secrets holds secret environment variables. Each entry is stored in the
	// Job's owned Secret and injected via a secretKeyRef, so values never appear
	// in the Job or Pod manifest. The map keys are the env var names — there is
	// no separate key list to keep in sync.
	Secrets map[string]string
	// Labels are applied to the Job and its Secret. Providers should set the
	// standard service labels so the resources are discoverable and cleaned up
	// with the service.
	Labels map[string]string
	// ImagePullSecrets names Secrets used to pull Image from a private registry.
	ImagePullSecrets []string

	// Timeout bounds the Job's total run time (activeDeadlineSeconds).
	// Zero means DefaultJobTimeout.
	Timeout time.Duration
	// TTL is how long a finished Job is kept before garbage collection
	// (ttlSecondsAfterFinished). Zero means DefaultJobTTL.
	TTL time.Duration
	// BackoffLimit bounds pod retries. Nil means DefaultJobBackoffLimit.
	BackoffLimit *int32
	// Resources sets the container resource requests/limits.
	Resources corev1.ResourceRequirements

	// Customize, if set, is applied to the fully-built Job before it is created.
	// It is the escape hatch for the rare field this struct does not model.
	Customize func(*batchv1.Job)
}

// JobRunner dispatches and inspects one-shot Kubernetes Jobs for any detached
// work (backups, restores, migrations).
type JobRunner struct {
	kube ctrlclient.Client
	// Reads pod logs, which the controller-runtime client cannot.
	pods corev1client.PodsGetter
}

// NewJobRunner returns a JobRunner backed by the given clients. Pass a
// clientset's CoreV1() as pods.
func NewJobRunner(kube ctrlclient.Client, pods corev1client.PodsGetter) JobRunner {
	return JobRunner{kube: kube, pods: pods}
}

// Run dispatches the Job described by spec into namespace. It is idempotent: if
// a Job of the same name already exists it is left as it is, since a Job's pod
// template cannot change. When spec.Secrets is non-empty, Run then server-side
// applies the credentials Secret, owned by the Job so it is deleted with it,
// and current even on a re-dispatch. The pod waits for the Secret to exist.
// If an unfinished Job needs a key that spec.Secrets lacks, Run fails and leaves
// the Secret as it is; use Replace to change a Job's keys.
// The client needs a field owner for the apply, as ctrlclient.Options.FieldOwner
// sets.
func (r JobRunner) Run(ctx context.Context, namespace string, spec JobSpec) error {
	job := buildJob(spec, namespace)
	err := r.kube.Create(ctx, job)
	if apierrors.IsAlreadyExists(err) {
		err = r.kube.Get(ctx, ctrlclient.ObjectKeyFromObject(job), job)
	}
	if err != nil {
		return fmt.Errorf("creating job %s: %w", spec.Name, err)
	}
	if len(spec.Secrets) == 0 {
		return nil
	}
	if missing := missingSecretKeys(job, spec.Secrets); len(missing) > 0 {
		return fmt.Errorf("job %s already exists and needs secret keys missing from the spec: %s", spec.Name, strings.Join(missing, ", "))
	}
	if err := r.kube.Apply(ctx, buildJobSecret(spec, job), ctrlclient.ForceOwnership); err != nil {
		return fmt.Errorf("applying credentials secret for job %s: %w", spec.Name, err)
	}
	return nil
}

// State returns a point-in-time snapshot of the named Job. A Job that does not
// exist is reported as JobNotFound with no error. A failed Job's Reason is
// enriched with the tail of the failed pod's logs when they can be read.
func (r JobRunner) State(ctx context.Context, namespace, name string) (JobState, error) {
	job := &batchv1.Job{}
	if err := r.kube.Get(ctx, ctrlclient.ObjectKey{Namespace: namespace, Name: name}, job); err != nil {
		if apierrors.IsNotFound(err) {
			return JobState{Phase: JobNotFound}, nil
		}
		return JobState{}, fmt.Errorf("getting job %s: %w", name, err)
	}

	state := JobState{
		Phase:      JobPending,
		StartedAt:  timePtr(job.Status.StartTime),
		FinishedAt: timePtr(job.Status.CompletionTime),
	}
	switch {
	case jobConditionTrue(job, batchv1.JobComplete):
		state.Phase = JobSucceeded
	case jobConditionTrue(job, batchv1.JobFailed):
		state.Phase = JobFailed
		state.Reason = r.failureReason(ctx, job)
		if state.FinishedAt == nil {
			state.FinishedAt = conditionTime(job, batchv1.JobFailed)
		}
	case job.Status.Active > 0:
		state.Phase = JobRunning
	}
	return state, nil
}

// Delete removes the named Job and its credentials Secret. Resources that no
// longer exist are not an error, so Delete is safe to call unconditionally.
func (r JobRunner) Delete(ctx context.Context, namespace, name string) error {
	meta := metav1.ObjectMeta{Namespace: namespace, Name: name}
	// The API server orphans a Job's pods unless told otherwise.
	err := r.kube.Delete(ctx, &batchv1.Job{ObjectMeta: meta}, ctrlclient.PropagationPolicy(metav1.DeletePropagationBackground))
	if ctrlclient.IgnoreNotFound(err) != nil {
		return fmt.Errorf("deleting job %s: %w", name, err)
	}
	// The Secret goes with the Job it is owned by; delete it here too, so it is
	// gone when Delete returns.
	if err := r.kube.Delete(ctx, &corev1.Secret{ObjectMeta: meta}); ctrlclient.IgnoreNotFound(err) != nil {
		return fmt.Errorf("deleting credentials secret for job %s: %w", name, err)
	}
	return nil
}

// Replace deletes any existing Job of the same name and dispatches a fresh one.
// It is the retry path: a failed Job must be removed before it can be re-run,
// because Run is a no-op while a Job of the same name exists. If the previous
// Job is still terminating the re-dispatch no-ops; call again on the next poll.
func (r JobRunner) Replace(ctx context.Context, namespace string, spec JobSpec) error {
	if err := r.Delete(ctx, namespace, spec.Name); err != nil {
		return err
	}
	return r.Run(ctx, namespace, spec)
}

// failureReason returns the Job's failure condition message, enriched with the
// tail of the failed pod's logs when they can be read. The condition alone
// ("BackoffLimitExceeded") rarely explains what went wrong; the logs do.
func (r JobRunner) failureReason(ctx context.Context, job *batchv1.Job) string {
	reason := conditionMessage(job, batchv1.JobFailed)
	logs := r.failedPodLogs(ctx, job.Namespace, job.Name)
	if logs == "" {
		return reason
	}
	if reason == "" {
		return logs
	}
	return reason + ": " + logs
}

// failedPodLogs returns the tail of the logs of a pod belonging to the Job. With
// a Never restart policy each attempt gets its own pod, so the newest one is the
// interesting failure; earlier attempts are tried in turn because the last pod
// may never have started (e.g. ImagePullBackOff) and have no logs at all.
// Best-effort: any error yields an empty string.
func (r JobRunner) failedPodLogs(ctx context.Context, namespace, jobName string) string {
	var list corev1.PodList
	if err := r.kube.List(ctx, &list, ctrlclient.InNamespace(namespace), ctrlclient.MatchingLabels{"job-name": jobName}); err != nil {
		return ""
	}
	pods := list.Items
	// Kubernetes does not guarantee list item order, so sort by creation timestamp
	// to try the newest pod(s) first.
	sort.Slice(pods, func(i, j int) bool {
		ti, tj := pods[i].CreationTimestamp, pods[j].CreationTimestamp
		return tj.Before(&ti)
	})
	tail := failureLogTailLines
	for _, pod := range pods {
		logs, err := r.pods.Pods(namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container: jobContainerName,
			TailLines: &tail,
		}).DoRaw(ctx)
		if err == nil && len(logs) > 0 {
			return string(logs)
		}
	}
	return ""
}

func buildJob(spec JobSpec, namespace string) *batchv1.Job {
	ttl := int32(durationSeconds(spec.TTL, DefaultJobTTL))
	deadline := durationSeconds(spec.Timeout, DefaultJobTimeout)
	backoff := DefaultJobBackoffLimit
	if spec.BackoffLimit != nil {
		backoff = *spec.BackoffLimit
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: spec.Name, Namespace: namespace, Labels: spec.Labels},
		Spec: batchv1.JobSpec{
			TTLSecondsAfterFinished: &ttl,
			ActiveDeadlineSeconds:   &deadline,
			BackoffLimit:            &backoff,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: spec.Labels},
				Spec: corev1.PodSpec{
					// OnFailure retries the container inside the same pod, and the controller deletes
					// that pod on BackoffLimitExceeded, so the only copy of the failure logs is gone.
					// Never gives every attempt its own retained pod.
					RestartPolicy:    corev1.RestartPolicyNever,
					ImagePullSecrets: imagePullSecrets(spec.ImagePullSecrets),
					Containers: []corev1.Container{{
						Name:            jobContainerName,
						Image:           spec.Image,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Command:         spec.Command,
						Args:            spec.Args,
						Env:             buildEnv(spec),
						Resources:       spec.Resources,
					}},
				},
			},
		},
	}
	if spec.Customize != nil {
		spec.Customize(job)
	}
	return job
}

// missingSecretKeys returns the keys of the Job's own Secret that its pods need
// but secrets lacks. A finished Job starts no more pods, so it needs none.
func missingSecretKeys(job *batchv1.Job, secrets map[string]string) []string {
	if jobConditionTrue(job, batchv1.JobComplete) || jobConditionTrue(job, batchv1.JobFailed) {
		return nil
	}
	var missing []string
	for _, c := range job.Spec.Template.Spec.Containers {
		for _, e := range c.Env {
			if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				continue
			}
			ref := e.ValueFrom.SecretKeyRef
			if ref.Name != job.Name || (ref.Optional != nil && *ref.Optional) {
				continue
			}
			if _, ok := secrets[ref.Key]; !ok {
				missing = append(missing, ref.Key)
			}
		}
	}
	return missing
}

func buildJobSecret(spec JobSpec, job *batchv1.Job) *corev1ac.SecretApplyConfiguration {
	data := make(map[string][]byte, len(spec.Secrets))
	for k, v := range spec.Secrets {
		data[k] = []byte(v)
	}
	return corev1ac.Secret(job.Name, job.Namespace).
		WithLabels(spec.Labels).
		WithOwnerReferences(metav1ac.OwnerReference().
			WithAPIVersion(batchv1.SchemeGroupVersion.String()).
			WithKind("Job").
			WithName(job.Name).
			WithUID(job.UID)).
		WithType(corev1.SecretTypeOpaque).
		WithData(data)
}

// buildEnv builds the container env: plain vars from Env, then secret vars from
// Secrets routed through a secretKeyRef against the Job's own Secret. Both are
// emitted in sorted key order so the produced Job is deterministic.
func buildEnv(spec JobSpec) []corev1.EnvVar {
	out := make([]corev1.EnvVar, 0, len(spec.Env)+len(spec.Secrets))
	for _, k := range sortedKeys(spec.Env) {
		out = append(out, corev1.EnvVar{Name: k, Value: spec.Env[k]})
	}
	for _, k := range sortedKeys(spec.Secrets) {
		out = append(out, corev1.EnvVar{
			Name: k,
			ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: spec.Name},
					Key:                  k,
				},
			},
		})
	}
	return out
}

// imagePullSecrets maps secret names to LocalObjectReferences, returning nil for
// an empty list so the pod spec stays clean when none are set.
func imagePullSecrets(names []string) []corev1.LocalObjectReference {
	if len(names) == 0 {
		return nil
	}
	refs := make([]corev1.LocalObjectReference, len(names))
	for i, n := range names {
		refs[i] = corev1.LocalObjectReference{Name: n}
	}
	return refs
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func durationSeconds(d, fallback time.Duration) int64 {
	if d <= 0 {
		d = fallback
	}
	return int64(d.Seconds())
}

func jobConditionTrue(job *batchv1.Job, t batchv1.JobConditionType) bool {
	for _, c := range job.Status.Conditions {
		if c.Type == t {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func conditionMessage(job *batchv1.Job, t batchv1.JobConditionType) string {
	for _, c := range job.Status.Conditions {
		if c.Type != t {
			continue
		}
		if c.Message != "" {
			return c.Message
		}
		if c.Reason != "" {
			return c.Reason
		}
	}
	return "unknown reason"
}

func conditionTime(job *batchv1.Job, t batchv1.JobConditionType) *time.Time {
	for _, c := range job.Status.Conditions {
		if c.Type == t && !c.LastTransitionTime.IsZero() {
			return timePtr(&c.LastTransitionTime)
		}
	}
	return nil
}

func timePtr(t *metav1.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	out := t.Time
	return &out
}
