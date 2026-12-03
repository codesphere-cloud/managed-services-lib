// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package coco_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestCoco(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "CoCo Suite")
}
