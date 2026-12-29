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

package root

import (
	"os"

	"github.com/spf13/cobra"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
)

// JSONOutput reports the format selected by the parsed flags and environment.
// An explicit --json (including --json=false) takes precedence over --output.
func JSONOutput(cmd *cobra.Command) bool {
	if cmd.Flags().Changed("json") {
		json, _ := cmd.Flags().GetBool("json")
		return json
	}
	if output := cmd.Root().PersistentFlags().Lookup("output"); output.Changed {
		return output.Value.String() == "json"
	}
	return os.Getenv("CIRCLE_OUTPUT") == "json"
}

func applyOutputFormat(cmd *cobra.Command) error {
	// Extension arguments are parsed by the extension itself.
	if cmd.DisableFlagParsing {
		return nil
	}
	output := cmd.Root().PersistentFlags().Lookup("output")
	switch output.Value.String() {
	case "text", "json":
	default:
		return clierrors.New("flags.invalid_output", "Invalid output format", "Use text or json for --output.").
			WithExitCode(clierrors.ExitBadArguments)
	}

	if cmd.Flags().Lookup("json") != nil && !cmd.Flags().Changed("json") && JSONOutput(cmd) {
		// Set the existing flag so each command keeps its own JSON renderer.
		return cmd.Flags().Set("json", "true")
	}
	return nil
}
