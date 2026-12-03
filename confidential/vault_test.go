// Copyright (c) Codesphere Inc.
// SPDX-License-Identifier: Apache-2.0

package confidential_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/codesphere-cloud/managed-services-lib/confidential"
)

var _ = Describe("ParseVaultRef", func() {
	DescribeTable("resolves a reference to its path below app-secrets",
		func(value, want string) {
			p, err := confidential.ParseVaultRef(value)

			Expect(err).NotTo(HaveOccurred())
			Expect(p).To(Equal(want))
		},
		Entry("a plain name", "${{ vault['db-password'] }}", "db-password"),
		Entry("a nested path", "${{ vault['pg/admin'] }}", "pg/admin"),
		Entry("escaped quotes", "${{ vault['it''s'] }}", "it's"),
		Entry("a cleaned path", "${{ vault['a/./b//c'] }}", "a/b/c"),
		Entry("a leading slash", "${{ vault['/abs'] }}", "abs"),
		Entry("dot-dot that stays inside", "${{ vault['a/../b'] }}", "b"),
		Entry("dot-dot back into app-secrets", "${{ vault['../app-secrets/x'] }}", "x"),
	)

	DescribeTable("ignores plaintext",
		func(value string) {
			p, err := confidential.ParseVaultRef(value)

			Expect(err).NotTo(HaveOccurred())
			Expect(p).To(BeEmpty())
		},
		Entry("a password", "hunter2"),
		Entry("empty", ""),
		Entry("a lone brace", "{{ not a ref }}"),
	)

	DescribeTable("rejects a path outside app-secrets",
		func(value string) {
			_, err := confidential.ParseVaultRef(value)

			Expect(err).To(MatchError(ContainSubstring("must name a secret inside app-secrets")))
		},
		Entry("parent directory", "${{ vault['../other'] }}"),
		Entry("dot-dot through a subdirectory", "${{ vault['a/../../b'] }}"),
		Entry("app-secrets itself", "${{ vault['.'] }}"),
		Entry("a sibling with the same prefix", "${{ vault['../app-secrets-x/y'] }}"),
	)

	DescribeTable("rejects other template references",
		func(value string) {
			_, err := confidential.ParseVaultRef(value)

			Expect(err).To(MatchError("must be a single vault reference like ${{ vault['path/to/secret'] }}"))
		},
		Entry("another function", "${{ env['X'] }}"),
		Entry("a reference with surrounding text", "pre ${{ vault['x'] }}"),
		Entry("two references", "${{ vault['a'] }}${{ vault['b'] }}"),
		Entry("an unescaped quote", "${{ vault['it's'] }}"),
		Entry("double quotes", `${{ vault["x"] }}`),
		Entry("an empty path", "${{ vault[''] }}"),
	)
})
