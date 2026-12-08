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
	"fmt"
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

type getEntry struct {
	ID            uuid.UUID          `json:"id"`
	Name          string             `json:"name"`
	Description   string             `json:"description,omitempty"`
	Version       string             `json:"version"`
	LatestVersion string             `json:"latest_version"`
	Versions      []string           `json:"versions"`
	Flags         []function.Flag    `json:"flags"`
	Outputs       []function.Output  `json:"outputs"`
	Commands      []function.Command `json:"commands"`
	Example       string             `json:"example,omitempty"`
}

func newGetCmd() *cobra.Command {
	var (
		version string
		jsonOut bool
	)

	cmd := &cobra.Command{
		Use:     "get <name>",
		Aliases: []string{"show"},
		Short:   "Show a function's versions and arguments",
		Long: heredoc.Docf(`
			Show a function's published versions and the arguments one accepts.

			A bare name resolves against %[1]sgithub.com/circleci-functions%[1]s.

			JSON fields: id, name, description, version, latest_version,
			versions, flags, outputs, commands, example.
		`, "`"),
		Example: heredoc.Doc(`
			# Show a function at its latest version
			$ circleci function get setup-go

			# Show a specific version, or a function published elsewhere
			$ circleci function get github.com/myorg/my-fn --version v1.0.0

			# List the arguments it accepts
			$ circleci function get setup-go --json --jq '.flags[].name'
		`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			client := cmdutil.LoadClientOptionalAuth(ctx)
			return runGet(ctx, client, args[0], version, jsonOut)
		},
	}

	cmd.Flags().StringVar(&version, "version", "", "version to show (default: the latest release)")
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)

	return cmd
}

func runGet(ctx context.Context, client *apiclient.Client, arg, version string, jsonOut bool) error {
	name, err := function.ExpandName(arg)
	if err != nil {
		return err
	}
	if version != "" {
		if err := function.ValidateVersion(version); err != nil {
			return err
		}
	}

	sp := iostream.Spinner(ctx, !jsonOut, fmt.Sprintf("Fetching %s", name))
	// A build named by --version is found without the flag.
	fn, err := client.GetFunctionByName(ctx, name, function.IsBuild(version))
	if err != nil {
		sp.Stop()
		return apiErr(client, err, name)
	}

	wanted := version
	if wanted == "" {
		if fn.LatestVersion == "" {
			sp.Stop()
			return noVersionsErr(name)
		}
		wanted = fn.LatestVersion
	}

	versions := make([]string, 0, len(fn.Versions))
	for _, v := range fn.Versions {
		versions = append(versions, v.Version)
	}

	ref, ok := fn.Find(wanted)
	if !ok {
		sp.Stop()
		return versionNotPublishedErr(name, wanted, versions)
	}

	descriptor, err := client.GetFunctionVersion(ctx, ref.ID)
	sp.Stop()
	if err != nil {
		return versionErr(client, err, name, ref.Version)
	}

	description := fn.Description
	if published, ok := descriptor.Content["description"].(string); ok && published != "" {
		description = published
	}
	flags := function.Flags(descriptor.Content)
	if flags == nil {
		flags = []function.Flag{}
	}
	outputs := function.Outputs(descriptor.Content)
	if outputs == nil {
		outputs = []function.Output{}
	}
	// The config that runs this version, which the toolkit renders at release.
	example, _ := descriptor.Content["example"].(string)

	entry := getEntry{
		ID:            fn.ID,
		Name:          fn.Name,
		Description:   description,
		Version:       ref.Version,
		LatestVersion: fn.LatestVersion,
		Versions:      versions,
		Flags:         flags,
		Outputs:       outputs,
		Commands:      function.Commands(descriptor.Content, function.AliasFor(fn.Name)),
		Example:       example,
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, entry)
	}

	printFunction(ctx, entry)
	return nil
}

func printFunction(ctx context.Context, e getEntry) {
	// Only escape when glamour will render the markdown; the no-color path
	// prints the raw string and must stay byte-identical to what was published.
	escape := iostream.ColorEnabled(ctx)

	md := fmt.Sprintf("# %s\n\n", maybeEscape(e.Name, escape))
	if e.Description != "" {
		md += maybeEscape(e.Description, escape) + "\n\n"
	}
	md += fmt.Sprintf("**Version:** %s\n**Latest:** %s\n", e.Version, e.LatestVersion)

	if len(e.Flags) > 0 {
		md += "\n## Arguments\n" + flagTable(e.Flags, escape)
	}

	if len(e.Commands) > 0 {
		md += "\n## Commands\n"
		for _, c := range e.Commands {
			md += fmt.Sprintf("\n### %s\n\n", maybeEscape(c.Name, escape))
			if c.Description != "" {
				md += maybeEscape(c.Description, escape) + "\n\n"
			}
			md += "```yaml\n" + c.Step + "\n```\n"
			if len(c.Flags) > 0 {
				md += "\n" + flagTable(c.Flags, escape)
			}
		}
	}

	if len(e.Outputs) > 0 {
		table := mdtable.New("Output", "Type", "Secret", "Description")
		for _, o := range e.Outputs {
			table.Row(tableCell(o.Name, escape), tableCell(o.Type, escape), secretCell(o.Secret), tableCell(o.Description, escape))
		}
		md += "\n## Outputs\n" + table.Render()
	}

	if e.Example != "" {
		md += "\n## Example\n\n```yaml\n" + strings.TrimRight(e.Example, "\n") + "\n```\n"
	}

	if len(e.Versions) > 0 {
		table := mdtable.New("Version")
		for _, v := range e.Versions {
			table.Row(v)
		}
		md += "\n## Published versions\n" + table.Render()
	}

	iostream.PrintMarkdown(ctx, md)
}

func flagTable(flags []function.Flag, escape bool) string {
	table := mdtable.New("Argument", "Type", "Default", "Description")
	for _, f := range flags {
		table.Row(tableCell(f.Name, escape), tableCell(f.Type, escape), tableCell(f.Default, escape), tableCell(f.Description, escape))
	}
	return table.Render()
}

func secretCell(secret bool) string {
	if secret {
		return "yes"
	}
	return "no"
}
