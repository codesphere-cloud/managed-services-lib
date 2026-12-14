// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/codesphere-cloud/managed-services-lib/provider"
)

type Config struct {
	VHSMURL      string
	StorageClass string
	// SecretSyncImage is only for the Dyneemes secret syncer, not ESO.
	SecretSyncImage string
	// UseESO syncs Secrets with the confidential External Secrets Operator
	// instead of the Dyneemes secret syncer. Needs Dyneemes 1.5 with EAT.
	UseESO bool
	// ClusterSecretStores maps vHSM URLs to the pre-provisioned
	// ClusterSecretStores ESO reads them through.
	ClusterSecretStores map[string]string
}

// Resolve picks the vHSM and checks that the cluster can host a confidential
// service on it with the configured secret backend.
func (c Config) Resolve(vhsmAddress *string) (Config, error) {
	if vhsmAddress != nil {
		c.VHSMURL = *vhsmAddress
	}
	switch {
	case c.VHSMURL == "":
		return Config{}, fmt.Errorf("%w: VHSM Address not defined. Please specify a vhsmAddress or contact the cluster administrator to define a default address", provider.ErrInvalidArgument)
	case c.StorageClass == "":
		return Config{}, fmt.Errorf("%w: Confidential storage class not defined. Please contact the cluster administrator", provider.ErrInvalidArgument)
	case c.UseESO:
		if _, ok := c.clusterSecretStore(); !ok {
			return Config{}, fmt.Errorf("%w: No secret store is configured for this vHSM address. Please contact the cluster administrator", provider.ErrInvalidArgument)
		}
	case c.SecretSyncImage == "":
		return Config{}, fmt.Errorf("%w: Secret sync image not defined. Please contact the cluster administrator", provider.ErrInvalidArgument)
	}
	return c, nil
}

// Validate checks the cluster's config at startup.
func (c Config) Validate() error {
	if !c.UseESO {
		return nil
	}
	if len(c.ClusterSecretStores) == 0 {
		return errors.New("ESO needs at least one ClusterSecretStore")
	}
	var errs []error
	seen := make(map[string]string, len(c.ClusterSecretStores))
	for vhsmURL, store := range c.ClusterSecretStores {
		for _, msg := range validation.IsDNS1123Subdomain(store) {
			errs = append(errs, fmt.Errorf("ClusterSecretStore %q of vHSM %s: %s", store, vhsmURL, msg))
		}
		key := normalizeVHSMURL(vhsmURL)
		if key == "" {
			errs = append(errs, fmt.Errorf("ClusterSecretStore %q has no vHSM URL", store))
		} else if other, ok := seen[key]; ok {
			errs = append(errs, fmt.Errorf("vHSM URLs %s and %s are the same", other, vhsmURL))
		}
		seen[key] = vhsmURL
	}
	if c.VHSMURL != "" {
		if _, ok := c.clusterSecretStore(); !ok {
			errs = append(errs, fmt.Errorf("default vHSM %s has no ClusterSecretStore", c.VHSMURL))
		}
	}
	return errors.Join(errs...)
}

func (c Config) clusterSecretStore() (string, bool) {
	want := normalizeVHSMURL(c.VHSMURL)
	for vhsmURL, store := range c.ClusterSecretStores {
		if normalizeVHSMURL(vhsmURL) == want {
			return store, true
		}
	}
	return "", false
}

// Scheme and host are case-insensitive and trailing slashes of the path don't
// matter. The rest of the URL must match exactly.
func normalizeVHSMURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u.String()
}
