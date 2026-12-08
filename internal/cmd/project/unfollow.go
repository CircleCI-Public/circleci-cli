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

package project

import (
	"context"
	"fmt"

	"github.com/MakeNowJust/heredoc"
	"github.com/spf13/cobra"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/gitremote"
)

func newUnfollowCmd() *cobra.Command {
	var projectSlug string

	cmd := &cobra.Command{
		Use:   "unfollow",
		Short: "Unfollow a project",
		Long: heredoc.Doc(`
			Stop following a CircleCI project, so it no longer appears in your
			dashboard and you stop receiving its status updates.

			Unfollowing affects only you: the project keeps building for everyone
			else. Unfollowing a project you do not follow is a no-op.
		`),
		Example: heredoc.Doc(`
			# Unfollow the project for the current git repository
			$ circleci project unfollow

			# Unfollow a specific project
			$ circleci project unfollow --project gh/myorg/myrepo

			# Unfollow a Bitbucket project
			$ circleci project unfollow --project bb/myorg/myrepo
		`),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}

			return runProjectUnfollow(ctx, client, projectSlug)
		},
	}

	cmd.Flags().StringVar(&projectSlug, "project", "", "Project slug (e.g. gh/org/repo); defaults to git remote")

	return cmd
}

func runProjectUnfollow(ctx context.Context, client *apiclient.Client, projectSlug string) error {
	if projectSlug == "" {
		info, err := gitremote.Detect()
		if err != nil {
			return cmdutil.GitDetectErr(err, "Or specify the project: circleci project unfollow --project gh/org/repo")
		}
		projectSlug = info.Slug
	}

	vcsType, org, repo, err := cmdutil.ParseSlug(projectSlug)
	if err != nil {
		return clierrors.New("args.invalid_slug", "Invalid project slug",
			fmt.Sprintf("%q is not a valid project slug.", projectSlug)).
			WithSuggestions("Use the form: vcs/org/repo (e.g. gh/myorg/myrepo)").
			WithExitCode(clierrors.ExitBadArguments)
	}

	if apiErr := client.UnfollowProject(ctx, vcsType, org, repo); apiErr != nil {
		return cmdutil.APIErr(apiErr, projectSlug, "project.unfollow_failed", "Could not unfollow project %q.")
	}

	iostream.Printf(ctx, "%s No longer following %s\n", iostream.SymbolOK(ctx), projectSlug)
	return nil
}
