// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const appSecretsDir = "app-secrets"

var vaultRefRe = regexp.MustCompile(`^\$\{\{ vault\['((?:[^']|'')+)'\] \}\}$`)

// A plaintext value returns "": a confidential workload's secrets never leave the vHSM.
func ParseVaultRef(value string) (string, error) {
	match := vaultRefRe.FindStringSubmatch(value)
	if match == nil {
		if strings.Contains(value, "${{") {
			return "", errors.New("must be a single vault reference like ${{ vault['path/to/secret'] }}")
		}
		return "", nil
	}
	vaultPath := strings.ReplaceAll(match[1], "''", "'")
	rel, ok := appSecretPath(vaultPath)
	if !ok {
		return "", fmt.Errorf(`vault path "%s" must name a secret inside %s`, vaultPath, appSecretsDir)
	}
	return rel, nil
}

func vhsmAppSecretPath(workloadID, rel string) string {
	return path.Join("buckypaper/data/workloads", workloadID, appSecretsDir, rel)
}

func appSecretPath(vaultPath string) (string, bool) {
	joined := path.Join(appSecretsDir, vaultPath)
	rel, ok := strings.CutPrefix(joined, appSecretsDir+"/")
	return rel, ok && rel != ""
}
