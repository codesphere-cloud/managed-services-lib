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
	StorageClass        string
	ClusterSecretStores map[string]string
}

type Target struct {
	VHSMURL            string
	StorageClass       string
	ClusterSecretStore string
}

func (c Config) Resolve(vhsmAddress *string) (Target, error) {
	switch {
	case vhsmAddress == nil || *vhsmAddress == "":
		return Target{}, fmt.Errorf("%w: a confidential service needs a vhsmAddress", provider.ErrInvalidArgument)
	case c.StorageClass == "":
		return Target{}, fmt.Errorf("%w: Confidential storage class not defined. Please contact the cluster administrator", provider.ErrInvalidArgument)
	}
	want := normalizeVHSMURL(*vhsmAddress)
	for vhsmURL, store := range c.ClusterSecretStores {
		if normalizeVHSMURL(vhsmURL) == want {
			return Target{VHSMURL: strings.TrimSpace(*vhsmAddress), StorageClass: c.StorageClass, ClusterSecretStore: store}, nil
		}
	}
	return Target{}, fmt.Errorf("%w: No secret store is configured for this vHSM address. Please contact the cluster administrator", provider.ErrInvalidArgument)
}

func (c Config) Validate() error {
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
	return errors.Join(errs...)
}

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
