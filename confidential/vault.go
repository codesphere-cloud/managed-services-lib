// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package confidential

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const appSecretsDir = "app-secrets"

var vaultRefRe = regexp.MustCompile(`^\$\{\{ vault\['((?:[^']|'')+)'\] \}\}$`)

// ParseVaultRef turns a secret of a confidential workload, as Codesphere
// forwards it, into its path below the workload's app-secrets. A plaintext
// value returns "", since a confidential workload's secrets never leave the vHSM.
func ParseVaultRef(value string) (string, error) {
	match := vaultRefRe.FindStringSubmatch(value)
	if match == nil {
		if strings.Contains(value, "${{") {
			return "", errors.New("must be a single vault reference like ${{ vault['path/to/secret'] }}")
		}
		return "", nil
	}
	p := strings.ReplaceAll(match[1], "''", "'")
	rel, ok := appSecretPath(p)
	if !ok {
		return "", fmt.Errorf(`vault path "%s" must name a secret inside %s`, p, appSecretsDir)
	}
	return rel, nil
}

func appSecretPath(p string) (string, bool) {
	joined := path.Join(appSecretsDir, p)
	rel, ok := strings.CutPrefix(joined, appSecretsDir+"/")
	return rel, ok && rel != ""
}
