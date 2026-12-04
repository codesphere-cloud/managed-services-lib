// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package provider

import "errors"

// The errors a provider returns to answer with a specific status. HandleError
// in package api maps them.
var (
	// ErrServiceNotFound is returned when a service is not found.
	ErrServiceNotFound = errors.New("service not found")

	// ErrBackupNotFound is returned when a backup is not found.
	ErrBackupNotFound = errors.New("backup not found")

	// ErrInvalidArgument is returned when an argument is invalid.
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrServiceNotHealthy is returned when a service is not healthy.
	ErrServiceNotHealthy = errors.New("service not healthy")

	// ErrNamespaceNotFound is returned when the team namespace does not exist.
	ErrNamespaceNotFound = errors.New("namespace not found")

	ErrNotImplemented = errors.New("not implemented")

	// ErrConflict is returned when the service is busy with another operation
	// or changed while the request was handled, so retrying later can succeed.
	ErrConflict = errors.New("conflict")

	// ErrServiceUnavailable is returned when the service is not in a state to
	// carry out the request.
	ErrServiceUnavailable = errors.New("service unavailable")
)
