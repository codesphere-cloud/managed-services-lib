// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/codesphere-cloud/managed-services-lib/client"
	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const refreshInterval = "10s"

type Secrets struct {
	WorkloadID string
	TeamID     int
	Namespace  string
	Labels     map[string]string
	Secrets    []Secret
}

type Secret struct {
	Name   string
	Labels map[string]string
	Data   map[string]SecretValue
}

type SecretValue struct {
	literal  *string
	vhsmPath string
}

func Literal(v string) SecretValue { return SecretValue{literal: &v} }

func FromVHSM(appSecretPath string) SecretValue { return SecretValue{vhsmPath: appSecretPath} }

func (v SecretValue) source(workloadID string) (*string, string, error) {
	if v.literal != nil {
		return v.literal, "", nil
	}
	rel, ok := appSecretPath(v.vhsmPath)
	if !ok {
		return nil, "", fmt.Errorf("vHSM path %q must name a secret inside %s", v.vhsmPath, appSecretsDir)
	}
	return nil, vhsmAppSecretPath(workloadID, rel), nil
}

func (t Target) ApplySecrets(ctx context.Context, k client.KubernetesClient, s Secrets) error {
	objs, err := t.externalSecrets(s)
	if err != nil {
		return fmt.Errorf("%w: %w", provider.ErrInvalidArgument, err)
	}
	for _, o := range objs {
		u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
		if err != nil {
			return err
		}
		_, err = k.Create(ctx, model.ExternalSecretAPI, s.Namespace, &unstructured.Unstructured{Object: u})
		if err != nil && !errors.Is(err, client.ErrResourceConflict) {
			return fmt.Errorf("creating ExternalSecret %s: %w", o.Name, err)
		}
	}
	return nil
}

// Services created before ESO run a secret syncer with these objects.
var legacySyncerAPIs = []model.APIResource{model.DeploymentAPI, model.RoleBindingAPI, model.RoleAPI, model.ServiceAccountAPI}

func DeleteSecrets(ctx context.Context, k client.KubernetesClient, namespace, legacySyncer string, secretNames ...string) error {
	var errs []error
	del := func(api model.APIResource, name string) {
		err := k.Delete(ctx, model.ResourceRef{APIResource: api, Name: name, Namespace: namespace})
		if err != nil && !errors.Is(err, client.ErrResourceNotFound) {
			errs = append(errs, fmt.Errorf("deleting %s %s: %w", api.Plural, name, err))
		}
	}
	// Whatever fills a Secret writes it again, so it goes first.
	for _, api := range legacySyncerAPIs {
		del(api, legacySyncer)
	}
	for _, secret := range secretNames {
		del(model.ExternalSecretAPI, secret)
		del(model.SecretAPI, secret)
	}
	return errors.Join(errs...)
}

type externalSecret struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              externalSecretSpec `json:"spec"`
}

type externalSecretSpec struct {
	RefreshInterval string               `json:"refreshInterval"`
	SecretStoreRef  secretStoreRef       `json:"secretStoreRef"`
	Target          externalSecretTarget `json:"target"`
	Data            []externalSecretData `json:"data"`
}

type secretStoreRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type externalSecretTarget struct {
	Name           string         `json:"name"`
	CreationPolicy string         `json:"creationPolicy"`
	DeletionPolicy string         `json:"deletionPolicy"`
	Template       secretTemplate `json:"template"`
}

type secretTemplate struct {
	EngineVersion string                 `json:"engineVersion"`
	Metadata      secretTemplateMetadata `json:"metadata"`
	Data          map[string]string      `json:"data"`
}

type secretTemplateMetadata struct {
	Labels map[string]string `json:"labels,omitempty"`
}

type externalSecretData struct {
	SecretKey string    `json:"secretKey"`
	RemoteRef remoteRef `json:"remoteRef"`
}

type remoteRef struct {
	Key      string `json:"key"`
	Property string `json:"property"`
}

func (t Target) externalSecrets(s Secrets) ([]*externalSecret, error) {
	if s.WorkloadID == "" || t.ClusterSecretStore == "" || s.Namespace == "" {
		return nil, errors.New("secrets need a workload ID, ClusterSecretStore and namespace")
	}
	if len(s.Secrets) == 0 {
		return nil, errors.New("secrets need at least one Secret")
	}
	// The store reads from the root namespace, so every key names the team's namespace.
	vhsmNamespace := provider.NamespaceForTeam(s.TeamID)
	objs := make([]*externalSecret, 0, len(s.Secrets))
	for _, secret := range s.Secrets {
		template := make(map[string]string, len(secret.Data))
		var data []externalSecretData
		for _, key := range slices.Sorted(maps.Keys(secret.Data)) {
			literal, vhsmPath, err := secret.Data[key].source(s.WorkloadID)
			if err != nil {
				return nil, fmt.Errorf("secret %s key %s: %w", secret.Name, key, err)
			}
			// Quoted, so ESO doesn't run template syntax inside the value.
			if literal != nil {
				template[key] = "{{ " + strconv.Quote(*literal) + " }}"
				continue
			}
			template[key] = "{{ index . " + strconv.Quote(key) + " }}"
			data = append(data, externalSecretData{
				SecretKey: key,
				// The explicit data segment keeps ESO from adding one after the namespace.
				RemoteRef: remoteRef{Key: vhsmNamespace + "/" + vhsmPath, Property: "value"},
			})
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("secret %s needs a value from the vHSM", secret.Name)
		}
		objs = append(objs, &externalSecret{
			TypeMeta:   metav1.TypeMeta{APIVersion: "external-secrets.io/v1", Kind: "ExternalSecret"},
			ObjectMeta: metav1.ObjectMeta{Name: secret.Name, Namespace: s.Namespace, Labels: s.Labels},
			Spec: externalSecretSpec{
				RefreshInterval: refreshInterval,
				SecretStoreRef:  secretStoreRef{Kind: "ClusterSecretStore", Name: t.ClusterSecretStore},
				Target: externalSecretTarget{
					Name: secret.Name,
					// Retain keeps the Secret when a vHSM value goes missing.
					CreationPolicy: "Owner",
					DeletionPolicy: "Retain",
					Template: secretTemplate{
						EngineVersion: "v2",
						Metadata:      secretTemplateMetadata{Labels: secret.Labels},
						Data:          template,
					},
				},
				Data: data,
			},
		})
	}
	return objs, nil
}
