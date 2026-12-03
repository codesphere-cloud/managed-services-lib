// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// DefaultPausedReplicas is the replica count providers restore to on unpause when
// the stored replica count is missing or unparseable.
const DefaultPausedReplicas = 1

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

// NamespaceForTeam returns the namespace for a given team ID.
func NamespaceForTeam(teamID int) string {
	return fmt.Sprintf("rg-%d", teamID)
}

// ReplicasFromAnnotation parses the replica count stored in annotations under key,
// returning DefaultPausedReplicas when the annotation is missing or not an integer.
func ReplicasFromAnnotation(annotations map[string]string, key string) int {
	replicasStr, ok := annotations[key]
	if !ok {
		return DefaultPausedReplicas
	}
	replicas, err := strconv.Atoi(replicasStr)
	if err != nil {
		return DefaultPausedReplicas
	}
	return replicas
}

// EscapeJSONPointer escapes a string for use as a single JSON Pointer reference
// token (RFC 6901): "~" becomes "~0" and "/" becomes "~1". The "~" replacement
// must happen first.
func EscapeJSONPointer(s string) string {
	s = strings.ReplaceAll(s, "~", "~0")
	s = strings.ReplaceAll(s, "/", "~1")
	return s
}
