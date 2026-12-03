// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"fmt"

	"github.com/codesphere-cloud/managed-services-lib/provider"
)

type Config struct {
	VHSMURL         string
	StorageClass    string
	SecretSyncImage string
}

func (c Config) Resolve(vhsmAddress *string) (Config, error) {
	if vhsmAddress != nil {
		c.VHSMURL = *vhsmAddress
	}
	switch {
	case c.VHSMURL == "":
		return Config{}, fmt.Errorf("%w: VHSM Address not defined. Please specify a vhsmAddress or contact the cluster administrator to define a default address", provider.ErrInvalidArgument)
	case c.StorageClass == "":
		return Config{}, fmt.Errorf("%w: Confidential storage class not defined. Please contact the cluster administrator", provider.ErrInvalidArgument)
	case c.SecretSyncImage == "":
		return Config{}, fmt.Errorf("%w: Secret sync image not defined. Please contact the cluster administrator", provider.ErrInvalidArgument)
	}
	return c, nil
}
