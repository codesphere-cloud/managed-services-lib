// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/codesphere-cloud/managed-services-lib/model"
	"github.com/codesphere-cloud/managed-services-lib/provider"
)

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

// One ExternalSecret per Secret, named like it, reading through the
// ClusterSecretStore of the vHSM.
func (c Config) externalSecrets(s Secrets) ([]object, error) {
	store, ok := c.clusterSecretStore()
	if !ok {
		return nil, errors.New("no secret store is configured for this vHSM address. Please contact the cluster administrator")
	}
	// The store reads from the root namespace, so every key names the team's namespace.
	vhsmNamespace := provider.NamespaceForTeam(s.TeamID)
	objs := make([]object, 0, len(s.Secrets))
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
		objs = append(objs, object{model.ExternalSecretAPI, &externalSecret{
			TypeMeta:   metav1.TypeMeta{APIVersion: "external-secrets.io/v1", Kind: "ExternalSecret"},
			ObjectMeta: metav1.ObjectMeta{Name: secret.Name, Namespace: s.Namespace, Labels: s.Labels},
			Spec: externalSecretSpec{
				RefreshInterval: secretSyncRefreshInterval,
				SecretStoreRef:  secretStoreRef{Kind: "ClusterSecretStore", Name: store},
				Target: externalSecretTarget{
					Name: secret.Name,
					// The ExternalSecret owns the Secret; Retain keeps it when a vHSM value is missing.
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
		}})
	}
	return objs, nil
}
