// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

// Package example is a provider wired the way the Codesphere providers wire
// the lib, through its exported API only. A breaking change fails to compile
// here first, and the change it needs is the providers' migration.
package example

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/codesphere-cloud/managed-services-lib/api"
	"github.com/codesphere-cloud/managed-services-lib/config"
	"github.com/codesphere-cloud/managed-services-lib/kube"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const (
	ProviderType = "example"
	FieldOwner   = "ms-example"
	BackupImage  = "example-backup:1"

	replicasAnnotation = kube.LabelPrefix + "/replicas"
)

var deploymentGVK = appsv1.SchemeGroupVersion.WithKind("Deployment")

type Plan struct {
	Replicas int32 `json:"replicas"`
}

type Config struct {
	Image string `json:"image"`
}

type Secrets struct{}

type Details struct {
	Hostname string `json:"hostname"`
}

type UpdateParams struct {
	Plan *model.PlanSpec[Plan] `json:"plan"`
}

type Provider struct {
	k8s  ctrlclient.Client
	jobs kube.JobRunner
}

var (
	_ provider.Provider[Plan, Config, Secrets, Details, UpdateParams] = (*Provider)(nil)
	_ provider.Backups                                                = (*Provider)(nil)
	_ provider.Maintenance                                            = (*Provider)(nil)
)

func NewProvider(k8s ctrlclient.Client, pods corev1client.PodsGetter) *Provider {
	return &Provider{k8s: k8s, jobs: kube.NewJobRunner(k8s, pods)}
}

// Main is the provider's main function.
func Main() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	k8s, err := kube.NewClient(ctrlclient.Options{FieldOwner: FieldOwner})
	if err != nil {
		return err
	}
	clientset, err := kube.NewClientset()
	if err != nil {
		return err
	}
	server, err := api.NewServer(cfg, Routes(NewProvider(k8s, clientset.CoreV1())))
	if err != nil {
		return err
	}
	return server.Run()
}

// Routes is what Main mounts on the server.
func Routes(p *Provider) map[string]func(*gin.RouterGroup) {
	return map[string]func(*gin.RouterGroup){
		ProviderType: func(g *gin.RouterGroup) { api.RegisterRoutes(g, p, kube.HTTPError) },
	}
}

func (p *Provider) Create(ctx context.Context, req provider.CreateRequest[Plan, Config, Secrets]) error {
	labels := map[string]string{
		kube.ServiceIDLabel: string(req.ID),
		kube.ProviderLabel:  ProviderType,
		kube.TeamIDLabel:    strconv.Itoa(req.TeamID),
	}
	if req.Name != nil {
		labels[kube.NameLabel] = kube.SanitizeLabelValue(*req.Name)
	}
	selector := map[string]string{kube.ServiceIDLabel: string(req.ID)}
	return p.k8s.Apply(ctx, appsv1ac.Deployment(string(req.ID), kube.NamespaceForTeam(req.TeamID)).
		WithLabels(labels).
		WithAnnotations(map[string]string{replicasAnnotation: strconv.Itoa(int(req.Plan.Replicas))}).
		WithSpec(appsv1ac.DeploymentSpec().
			WithReplicas(req.Plan.Replicas).
			WithSelector(metav1ac.LabelSelector().WithMatchLabels(selector)).
			WithTemplate(corev1ac.PodTemplateSpec().
				WithLabels(selector).
				WithSpec(corev1ac.PodSpec().WithContainers(
					corev1ac.Container().WithName("app").WithImage(req.Config.Image))))))
}

func (p *Provider) List(ctx context.Context) ([]model.ServiceID, error) {
	ids, err := kube.ListByLabel(ctx, p.k8s, deploymentGVK, kube.ProviderLabel+"="+ProviderType)
	if err != nil {
		return nil, err
	}
	result := make([]model.ServiceID, len(ids))
	for i, id := range ids {
		result[i] = model.ServiceID(id)
	}
	return result, nil
}

func (p *Provider) GetStatus(ctx context.Context, ids []model.ServiceID) (map[model.ServiceID]model.ServiceStatus[Plan, Config, Details], error) {
	result := map[model.ServiceID]model.ServiceStatus[Plan, Config, Details]{}
	for _, id := range ids {
		dep, err := p.find(ctx, id)
		if errors.Is(err, provider.ErrServiceNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		paused := *dep.Spec.Replicas == 0
		plan := Plan{Replicas: *dep.Spec.Replicas}
		if paused {
			stored, err := kube.StoredReplicas(ctx, p.k8s, deploymentGVK, ctrlclient.ObjectKeyFromObject(dep), replicasAnnotation)
			if err != nil {
				return nil, err
			}
			plan.Replicas = int32(stored)
		}
		health := &model.Health{Status: model.HealthHealthy}
		if dep.Status.ReadyReplicas < *dep.Spec.Replicas {
			health.Status = model.HealthDegraded
		}
		status := provider.NewServiceStatus(plan, Config{Image: dep.Spec.Template.Spec.Containers[0].Image},
			Details{Hostname: fmt.Sprintf("%s.%s.svc", dep.Name, dep.Namespace)}, &paused, nil, health)
		status.Maintenance = []model.MaintenanceItem{}
		result[id] = status
	}
	return result, nil
}

func (p *Provider) Update(ctx context.Context, req provider.UpdateRequest[UpdateParams]) error {
	dep, err := p.find(ctx, req.ID)
	if err != nil {
		return err
	}
	replicas := *dep.Spec.Replicas
	if req.Params.Plan != nil {
		replicas = req.Params.Plan.Parameters.Replicas
	} else if *dep.Spec.Replicas == 0 {
		stored, err := kube.StoredReplicas(ctx, p.k8s, deploymentGVK, ctrlclient.ObjectKeyFromObject(dep), replicasAnnotation)
		if err != nil {
			return err
		}
		replicas = int32(stored)
	}
	desired := replicas
	if req.Pause != nil && *req.Pause {
		desired = 0
	}
	err = p.k8s.Patch(ctx, dep, kube.JSONPatch{
		{Op: "test", Path: "/spec/replicas", Value: *dep.Spec.Replicas},
		{Op: "replace", Path: "/spec/replicas", Value: desired},
		{Op: "add", Path: "/metadata/annotations/" + kube.EscapeJSONPointer(replicasAnnotation), Value: strconv.Itoa(int(replicas))},
	})
	// A failed test op: the replicas changed since they were read.
	if apierrors.IsInvalid(err) || apierrors.IsConflict(err) {
		return fmt.Errorf("%w: service %s changed meanwhile, retry", provider.ErrConflict, req.ID)
	}
	return err
}

func (p *Provider) Delete(ctx context.Context, id model.ServiceID) error {
	dep, err := p.find(ctx, id)
	if err != nil {
		return err
	}
	return ctrlclient.IgnoreNotFound(p.k8s.Delete(ctx, dep))
}

func (p *Provider) TakeBackup(ctx context.Context, req provider.BackupRequest) error {
	spec := kube.ServiceJob{
		Operation: kube.JobOpBackup,
		MsID:      string(req.MsID),
		MsName:    req.MsName,
		Key:       string(req.BackupID),
	}.Spec(kube.JobSpec{
		Image:   BackupImage,
		Command: []string{"/backup"},
		Env:     map[string]string{"BUCKET": req.Config.Bucket, "ENDPOINT_URL": req.Config.EndpointURL},
		Secrets: map[string]string{"SECRET_KEY": req.Secrets.SecretKey},
	})
	return p.jobs.Run(ctx, kube.NamespaceForTeam(req.TeamID), spec)
}

func (p *Provider) GetBackupStatus(ctx context.Context, req provider.BackupRequest) (model.BackupStatus, error) {
	state, err := p.jobs.State(ctx, kube.NamespaceForTeam(req.TeamID), kube.BackupJobName(req.BackupID))
	if err != nil {
		return model.BackupStatus{}, err
	}
	if state.Phase == kube.JobNotFound {
		return model.BackupStatus{}, fmt.Errorf("%w: %s", provider.ErrBackupNotFound, req.BackupID)
	}
	return kube.BackupStatusFromJob(state), nil
}

func (p *Provider) DeleteBackup(ctx context.Context, req provider.BackupRequest) error {
	return p.jobs.Delete(ctx, kube.NamespaceForTeam(req.TeamID), kube.BackupJobName(req.BackupID))
}

// Nothing is ever pending.
func (p *Provider) ApplyMaintenance(ctx context.Context, id model.ServiceID) error {
	_, err := p.find(ctx, id)
	return err
}

func (p *Provider) find(ctx context.Context, id model.ServiceID) (*appsv1.Deployment, error) {
	ns, err := kube.FindServiceNamespace(ctx, p.k8s, deploymentGVK, ProviderType, id)
	if err != nil {
		return nil, err
	}
	dep := &appsv1.Deployment{}
	if err := p.k8s.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: string(id)}, dep); err != nil {
		return nil, err
	}
	return dep, nil
}
