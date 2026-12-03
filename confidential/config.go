// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

// Package confidential runs services as confidential workloads (CoCo) on
// enclaive Dyneemes: pod annotations and tolerations for enclaved pods, and a
// secret syncer that copies a workload's secrets from its vHSM into
// Kubernetes Secrets.
package confidential

import (
	"fmt"
	"os"

	"github.com/codesphere-cloud/managed-services-lib/provider"
)

const DefaultSecretSyncImage = "ghcr.io/codesphere-cloud/docker/harbor.enclaive.cloud/dyneemes/secret-sync:v1.4.3-rc.18.2-labels"

const (
	// MinMemoryMiB: the runtime class adds 2Gi of overhead and images unpack
	// into guest RAM, so smaller pods fail with "no space left on device".
	MinMemoryMiB = 4096
	// MinStorageMiB: confidential volumes cannot be resized later.
	MinStorageMiB = 10240
)

// Config is the cluster's confidential compute setup.
type Config struct {
	VHSMURL         string
	StorageClass    string
	SecretSyncImage string
}

// LoadConfig reads COCO_VHSM_URL, COCO_STORAGE_CLASS and COCO_SECRET_SYNC_IMAGE.
func LoadConfig() Config {
	image := os.Getenv("COCO_SECRET_SYNC_IMAGE")
	if image == "" {
		image = DefaultSecretSyncImage
	}
	return Config{
		VHSMURL:         os.Getenv("COCO_VHSM_URL"),
		StorageClass:    os.Getenv("COCO_STORAGE_CLASS"),
		SecretSyncImage: image,
	}
}

// ResolveVHSMURL returns the vHSM the request names, else the cluster default.
func (c Config) ResolveVHSMURL(requested *string) (string, error) {
	if requested != nil && *requested != "" {
		return *requested, nil
	}
	if c.VHSMURL == "" {
		return "", fmt.Errorf("%w: VHSM Address not defined. Please specify a vhsmAddress or contact the cluster administrator to define a default address", provider.ErrInvalidArgument)
	}
	return c.VHSMURL, nil
}

func (c Config) ResolveStorageClass() (string, error) {
	if c.StorageClass == "" {
		return "", fmt.Errorf("%w: Confidential storage class not defined. Please contact the cluster administrator", provider.ErrInvalidArgument)
	}
	return c.StorageClass, nil
}

// VHSMNamespace is the vHSM namespace of a team's workloads.
func VHSMNamespace(teamID int) string {
	return fmt.Sprintf("rg-%d", teamID)
}
