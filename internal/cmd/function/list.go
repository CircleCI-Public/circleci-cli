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

package cmdfunction

import (
	"context"
	"strings"

	"github.com/MakeNowJust/heredoc"
	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/clikit/mdtable"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/function"
)

// descriptionMax caps the Description column; mdtable sizes a column to its
// widest cell, so one long description otherwise pads every row to match.
const descriptionMax = 72

type listEntry struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	LatestVersion string    `json:"latest_version"`
	Versions      []string  `json:"versions"`
}

func newListCmd() *cobra.Command {
	var (
		pinned        bool
		includePseudo bool
		jsonOut       bool
		configFile    string
	)

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List published CircleCI functions",
		Long: heredoc.Doc(`
			Builds, such as pseudo-versions (v0.5.2-0.20261007152818-72ffa3f7a023) and
			commit-suffixed versions (v0.5.4-2ad832a), appear only with --include-pseudo.

			JSON fields: id, name, description, latest_version, versions.
			With --pinned: alias, function, version.
		`),
		Example: heredoc.Doc(`
			# List published functions
			$ circleci function list

			# Include builds in each function's versions
			$ circleci function list --include-pseudo --json --jq '.[].versions'

			# List what this repository declares
			$ circleci function list --pinned

			# Get just the names
			$ circleci function list --json --jq '.[].name'
		`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if pinned {
				return runListPinned(ctx, configFile, jsonOut)
			}
			client := cmdutil.LoadClientOptionalAuth(ctx)
			return runList(ctx, client, includePseudo, jsonOut)
		},
	}

	cmd.Flags().BoolVar(&pinned, "pinned", false, "list the functions declared in the local config")
	cmd.Flags().BoolVar(&includePseudo, "include-pseudo", false, "include builds in each function's versions")
	cmdutil.AddPipelineConfigFlag(cmd, &configFile)
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)
	cmd.MarkFlagsMutuallyExclusive("pinned", "include-pseudo")

	return cmd
}

func runList(ctx context.Context, client *apiclient.Client, includePseudo, jsonOut bool) error {
	sp := iostream.Spinner(ctx, !jsonOut, "Fetching published functions")
	functions, err := client.ListFunctions(ctx, includePseudo)
	sp.Stop()
	if err != nil {
		if anonymousUnauthorized(client, err) {
			return cmdutil.TokenRequiredErr("list functions")
		}
		return cmdutil.APIErr(err, "published functions",
			"function.list_failed", "Could not list %s.",
			"Confirm CIRCLE_HOST points at a CircleCI installation with functions enabled")
	}

	entries := make([]listEntry, 0, len(functions))
	for _, fn := range functions {
		entry := listEntry{
			ID:            fn.ID,
			Name:          fn.Name,
			Description:   fn.Description,
			LatestVersion: fn.LatestVersion,
			Versions:      make([]string, 0, len(fn.Versions)),
		}
		for _, v := range fn.Versions {
			entry.Versions = append(entry.Versions, v.Version)
		}
		entries = append(entries, entry)
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, entries)
	}

	if len(entries) == 0 {
		iostream.ErrPrintln(ctx, "No published functions found.")
		return nil
	}

	// Only escape when glamour will render the markdown; the no-color path
	// prints the raw string and must stay byte-identical to what was published.
	escape := iostream.ColorEnabled(ctx)
	table := mdtable.New("Name", "Latest", "Description")
	for _, e := range entries {
		table.Row(maybeEscape(e.Name, escape), e.LatestVersion, summarize(e.Description, escape))
	}
	iostream.PrintMarkdown(ctx, "# Published functions\n"+table.Render()+
		"\nMissing a Function, one falls short, or one failed? `circleci feedback --type missing_function --function <name> \"<what you needed>\"` (also function_gap, function_failed, function_declined, function_other)\n")
	return nil
}

// summarize condenses a description into one table cell: its first line, with
// pipes escaped so they are not read as column separators, capped so a long
// description cannot widen every other row. Published descriptions run to
// several lines, including usage examples; --json carries the full text.
func summarize(description string, escape bool) string {
	first, _, _ := strings.Cut(description, "\n")
	first = strings.TrimSpace(first)
	if rs := []rune(first); len(rs) > descriptionMax {
		first = strings.TrimSpace(string(rs[:descriptionMax])) + "…"
	}
	// Escape after truncating, so a cut can never split the escape sequence.
	return tableCell(first, escape)
}

func runListPinned(ctx context.Context, path string, jsonOut bool) error {
	pins, err := function.ListPins(path)
	if err != nil {
		return err
	}

	if jsonOut {
		if pins == nil {
			pins = []function.Pin{}
		}
		return iostream.PrintJSON(ctx, pins)
	}

	if len(pins) == 0 {
		iostream.ErrPrintf(ctx, "No functions declared in %s.\n", path)
		return nil
	}

	escape := iostream.ColorEnabled(ctx)
	table := mdtable.New("Alias", "Function", "Version")
	for _, p := range pins {
		table.Row(maybeEscape(p.Alias, escape), maybeEscape(p.Function, escape), p.Version)
	}
	iostream.PrintMarkdown(ctx, "# Pinned functions\n"+table.Render())
	return nil
}
