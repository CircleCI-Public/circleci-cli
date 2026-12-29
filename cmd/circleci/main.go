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

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/jq"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmd/root"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/extension"
	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
)

var version = "dev"

func main() {
	// Ignore SIGPIPE so that piping to an early-exiting command (e.g. `head -5`)
	// surfaces as a normal EPIPE write error rather than terminating the process
	// with exit code 141. Go's I/O layer handles EPIPE silently on stdout/stderr.
	signal.Ignore(syscall.SIGPIPE)
	applyTZ()
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rootCmd := root.NewRootCmd(version)
	rootCmd.SetContext(ctx)
	var flagParseFailed bool
	rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		flagParseFailed = true
		return err
	})
	cmd, err := rootCmd.ExecuteC()
	if err != nil {
		// Extension binary disappeared between startup scan and exec — show a
		// clean error rather than leaking the ErrNotFound message.
		if notFound, ok := errors.AsType[*extension.ErrExtensionBinaryNotFound](err); ok {
			err = clierrors.New("extension.binary_unavailable", "Extension binary missing", notFound.Error()).
				WithSuggestions("Reinstall the extension",
					fmt.Sprintf("circleci extension install %s", notFound.Name),
				).
				WithExitCode(clierrors.ExitNotFound)
		}
		// Extension exit codes are not errors — propagate them directly.
		if exited, ok := errors.AsType[*extension.ErrExited](err); ok {
			if exited.Code < 0 {
				_, _ = fmt.Fprintln(os.Stderr, "extension terminated by signal")
			}
			return exited.ExitStatus()
		}
		// A failed --jq expression is a user input error, not an API/IO failure.
		// Convert it to a structured CLIError so it renders like other argument
		// errors — and so command paths that stream JSON can't mislabel it as an
		// API error. This covers every --jq command, since the error type comes
		// straight from the jq package.
		if jqErr, ok := errors.AsType[*jq.Error](err); ok {
			msg := jqErr.Error()
			if jqErr.Expr != "" {
				msg += "\nexpression: " + jqErr.Expr
			}
			err = clierrors.New("jq.eval_failed", "Invalid --jq expression", msg).
				WithSuggestions(
					"Check the --jq expression for syntax or type errors",
					"See the jq manual: https://jqlang.github.io/jq/manual/",
				).
				WithExitCode(clierrors.ExitBadArguments)
		}
		// A 410 anywhere means the server dropped this API version — override
		// before display so it renders as a "CLI out of date" error.
		if httpcl.HasStatusCode(err, http.StatusGone) {
			he, _ := errors.AsType[*httpcl.HTTPError](err)
			detail := "This version of circleci CLI is out of date."
			if he != nil {
				if msg := apiclient.ParseServerMessage(he.Body); msg != "" {
					detail = "This version of circleci CLI is out of date. " + msg
				}
			}
			err = clierrors.New("api.gone", "CLI out of date", detail).
				WithSuggestions("Upgrade to the latest version: https://circleci.com/docs/local-cli/").
				WithExitCode(clierrors.ExitAPIError)
		}
		// A 401 that no command mapped means the token was rejected — say which one,
		// since an env token silently overrides the saved login.
		if httpcl.HasStatusCode(err, http.StatusUnauthorized) {
			err = cmdutil.AuthFailedErr()
		}
		// Converted only after the rewrites above, which need the original error.
		if u, ok := errors.AsType[*cmdutil.UnhandledError](err); ok {
			err = u.CLIError()
		}
		jsonOutput := root.JSONOutput(cmd)
		if !cmd.DisableFlagParsing && (flagParseFailed || !cmd.Flags().Parsed()) {
			jsonOutput = jsonFlagPresent(cmd, os.Args[1:])
		}
		if cliErr, ok := errors.AsType[*clierrors.CLIError](err); ok {
			if jsonOutput {
				_, _ = fmt.Fprint(os.Stderr, cliErr.FormatJSON())
			} else {
				_, _ = fmt.Fprint(os.Stderr, cliErr.Format())
			}
			return cliErr.ExitCode
		}
		if jsonOutput {
			_, _ = fmt.Fprint(os.Stderr, clierrors.New("cli.error", "Command failed", err.Error()).FormatJSON())
		} else {
			_, _ = fmt.Fprintln(os.Stderr, err)
		}
		return clierrors.ExitGeneralError
	}
	return clierrors.ExitSuccess
}

// jsonFlagPresent checks output flags when Cobra could not finish parsing.
// ParseAll walks known flag values and stops at -- without modifying the
// command's flags. It can still see output flags after an unknown option.
func jsonFlagPresent(cmd *cobra.Command, args []string) bool {
	flags := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	flags.ParseErrorsAllowlist.UnknownFlags = true
	flags.AddFlagSet(cmd.InheritedFlags())
	flags.AddFlagSet(cmd.Flags())
	if f := flags.Lookup("json"); f == nil {
		flags.Bool("json", false, "")
	}

	var jsonSet, jsonOutput bool
	format := os.Getenv("CIRCLE_OUTPUT")
	outputFlag := cmd.Root().PersistentFlags().Lookup("output")
	_ = flags.ParseAll(args, func(flag *pflag.Flag, value string) error {
		switch {
		case flag.Name == "json":
			if enabled, err := strconv.ParseBool(value); err == nil {
				jsonSet, jsonOutput = true, enabled
			}
		case flag == outputFlag:
			format = value
		}
		return nil
	})
	if jsonSet {
		return jsonOutput
	}
	return format == "json"
}
