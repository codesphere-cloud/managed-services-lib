// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package client

import "errors"

var (
	// ErrResourceNotFound is returned when a resource is not found.
	ErrResourceNotFound = errors.New("resource not found")

	// ErrResourceConflict is returned when a resource already exists.
	ErrResourceConflict = errors.New("resource conflict")

	// ErrResourceInvalid is returned when a resource is invalid.
	ErrResourceInvalid = errors.New("resource invalid")

	// ErrKubernetesRequestFailed is returned when a Kubernetes API request fails.
	ErrKubernetesRequestFailed = errors.New("kubernetes request failed")
)
