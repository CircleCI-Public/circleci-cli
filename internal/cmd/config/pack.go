// Copyright (c) 2026 Circle Internet Services, Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.
//
// SPDX-License-Identifier: MIT

package cmdconfig

import (
	"fmt"

	"github.com/MakeNowJust/heredoc"
	"github.com/spf13/cobra"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/pack"
)

func newPackCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "pack <path>",
		Short: "Bundle split config files into a single YAML document",
		Annotations: map[string]string{
			"help:arguments": heredoc.Docf(`
				%[1]s<path>%[1]s is the path to a split config directory to pack,
				for example, %[1]s.circleci%[1]s or %[1]ssrc/ci%[1]s. The directory structure is
				mapped to YAML keys in the merged document.
			`, "`"),
		},
		Long: heredoc.Doc(`
			Merge a split CircleCI config directory into the single YAML document CircleCI
			accepts, printed to stdout.

			The directory structure maps to YAML keys: .circleci/config.yml merges at the
			top level, and .circleci/jobs/build.yml becomes jobs.build. Files whose names
			begin with "@" merge at the current level instead of nesting under a key.

			JSON fields (--json): packed_yaml, warnings[].path/line/message
		`),
		Example: heredoc.Doc(`
			# Pack the default config directory
			$ circleci config pack .circleci

			# Pack and pipe to validate
			$ circleci config pack .circleci | circleci config validate --config -

			# Pack a custom directory
			$ circleci config pack src/ci
		`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			packed, warnings, err := pack.Pack(args[0])
			if err != nil {
				return clierrors.New("config.pack_failed", "Config pack failed",
					fmt.Sprintf("Could not pack %q: %s", args[0], err)).
					WithExitCode(clierrors.ExitBadArguments)
			}
			if jsonOut {
				return iostream.PrintJSON(ctx, struct {
					PackedYAML string         `json:"packed_yaml"`
					Warnings   []pack.Warning `json:"warnings,omitempty"`
				}{PackedYAML: packed, Warnings: warnings})
			}
			// Warnings go to stderr so the packed document on stdout stays
			// pipeable into validate.
			for _, w := range warnings {
				_, _ = fmt.Fprintf(iostream.Err(ctx), "warning: %s\n", w)
			}
			_, _ = fmt.Fprint(iostream.Out(ctx), packed)
			return nil
		},
	}

	cmdutil.AddJSONFlag(cmd, &jsonOut)
	return cmd
}
