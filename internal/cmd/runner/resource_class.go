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

package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/MakeNowJust/heredoc"
	"github.com/google/uuid"
	"github.com/spf13/cobra"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/clikit/mdtable"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
)

func newResourceClassCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "resource-class <command>",
		Short: "Manage runner resource classes",
		Long: heredoc.Doc(`
			Manage runner resource classes.

			Resource classes define the type of runner available to your jobs.
			Each resource class belongs to a namespace (usually your organization).
		`),
	}

	cmdutil.AddGroup(cmd, "General commands",
		newResourceClassListCmd(),
		newResourceClassCreateCmd(),
	)
	cmdutil.AddGroup(cmd, "Targeted commands",
		newResourceClassDeleteCmd(),
		newResourceClassUpdateCmd(),
	)

	return cmd
}

// --- resource-class list ---

func newResourceClassListCmd() *cobra.Command {
	var org string
	var namespace string
	var resourceClass string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:     "list [namespace]",
		Aliases: []string{"ls"},
		Short:   "List runner resource classes",
		Args:    cobra.MaximumNArgs(1),
		Long: heredoc.Doc(`
			List CircleCI runner resource classes in an organization, a namespace, or by name.

			Pass the namespace as an argument or --namespace, not both.

			JSON fields: id, resource_class, description
		`),
		Example: heredoc.Doc(`
			# List resource classes for the org inferred from the git remote
			$ circleci runner resource-class list

			# List resource classes for a specific organization (slug)
			$ circleci runner resource-class list --org gh/my-org

			# List resource classes for a specific organization (UUID)
			$ circleci runner resource-class list --org f22b6566-597d-46d5-ba74-99ef5bb3d85c

			# List the resource classes in one namespace
			$ circleci runner resource-class list my-org

			# Output as JSON
			$ circleci runner resource-class list --org gh/my-org --json
		`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.BindPositional(cmd, args, "namespace", "org", "resource-class"); err != nil {
				return err
			}
			if len(args) > 0 && strings.Contains(args[0], "/") {
				return clierrors.New("runner.malformed_namespace", "Malformed namespace",
					fmt.Sprintf("%q is not a namespace: a namespace cannot contain \"/\".", args[0])).
					WithSuggestions(
						"To list one resource class, use --resource-class "+args[0],
						fmt.Sprintf("Run '%s --help' to see the usage", cmd.CommandPath()),
					).
					WithExitCode(clierrors.ExitBadArguments)
			}
			ctx := cmd.Context()
			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}
			return runResourceClassList(ctx, client, org, namespace, resourceClass, jsonOut)
		},
	}

	cmdutil.AddOrgFlag(cmd, &org, cmdutil.OrgFlag{DefaultsToGitRemote: true})
	cmd.Flags().StringVar(&namespace, "namespace", "", "Filter by namespace (organization)")
	cmd.Flags().StringVar(&resourceClass, "resource-class", "", "Filter by resource class (namespace/name or ID)")
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)
	cmd.MarkFlagsMutuallyExclusive("org", "resource-class", "namespace")
	return cmd
}

type resourceClassOutput struct {
	ID            string `json:"id"`
	ResourceClass string `json:"resource_class"`
	Description   string `json:"description"`
}

func runResourceClassList(ctx context.Context, client *apiclient.Client,
	org, namespace, resourceClass string, jsonOut bool) error {

	var (
		classes []apiclient.ResourceClass
		subject string
		err     error
	)
	switch {
	case resourceClass != "":
		// The endpoint filters by namespace/name only, so an ID is resolved first.
		_, isID, parseErr := parseResourceClassRef(resourceClass)
		if parseErr != nil {
			return parseErr
		}
		if isID {
			rc, err := resolveResourceClass(ctx, client, resourceClass)
			if err != nil {
				return err
			}
			resourceClass = rc.ResourceClass
		}
		subject = resourceClass
		classes, err = client.ListResourceClassesByClass(ctx, resourceClass)
	case namespace != "":
		subject = namespace
		classes, err = client.ListResourceClassesByNamespace(ctx, namespace)
	default:
		var orgID uuid.UUID
		orgID, err = cmdutil.ResolveOrgSlugOrID(ctx, client, org, "circleci runner resource-class list")
		if err != nil {
			return err
		}
		subject = orgID.String()
		classes, err = client.ListResourceClassesByOrg(ctx, orgID)
		if httpcl.HasStatusCode(err, http.StatusNotFound) {
			return orgNotAccessibleErr(orgID)
		}
	}
	if err != nil {
		if httpcl.HasStatusCode(err, http.StatusForbidden) {
			return runnerNotEnabledErr()
		}
		return apiErr(err, subject)
	}

	out := make([]resourceClassOutput, len(classes))
	for i, rc := range classes {
		out[i] = resourceClassOutput{
			ID:            rc.ID,
			ResourceClass: rc.ResourceClass,
			Description:   rc.Description,
		}
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, out)
	}

	if len(out) == 0 {
		iostream.Printf(ctx, "No resource classes found.\n")
		return nil
	}
	table := mdtable.New("Resource Class", "Description")
	for _, rc := range out {
		table.Row(rc.ResourceClass, rc.Description)
	}
	iostream.PrintMarkdown(ctx, "# Runner Resource Classes\n"+table.Render())
	return nil
}

// --- resource-class create ---

// defaultTokenNickname matches the nickname the legacy CLI used, so runner
// install instructions referring to the "default" token stay accurate.
const defaultTokenNickname = "default"

var runnerTermsNotice = heredoc.Doc(`
	If you have not already agreed to Runner Terms in a signed Order, then by continuing to install Runner, you are agreeing to CircleCI's Runner Terms which are found at: https://circleci.com/legal/runner-terms/.
	If you already agreed to Runner Terms in a signed Order, the Runner Terms in the signed Order supersede the Runner Terms in the web address above.
	If you did not already agree to Runner Terms through a signed Order and do not agree to the Runner Terms in the web address above, please do not install or use Runner.
`)

func newResourceClassCreateCmd() *cobra.Command {
	var org string
	var description string
	var generateToken bool
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "create <namespace>/<name>",
		Short: "Create a runner resource class",
		Annotations: map[string]string{
			"help:arguments": heredoc.Docf(`
				The resource class name must be given in the form %[1]snamespace/name%[1]s,
				where namespace is your organization name (for example, %[1]smy-org/my-runner%[1]s).
			`, "`"),
		},
		Long: heredoc.Doc(`
			Create a new CircleCI runner resource class. JSON fields: id, resource_class,
			description (token_id, token with --generate-token)
		`),
		Example: heredoc.Doc(`
			# Create a resource class in the org inferred from the git remote
			$ circleci runner resource-class create my-org/my-runner

			# Create in a specific organization
			$ circleci runner resource-class create my-org/my-runner --org gh/my-org

			# Create with a description
			$ circleci runner resource-class create my-org/my-runner --description "Linux amd64 runner"

			# Create a resource class and generate a token nicknamed "default"
			$ circleci runner resource-class create my-org/my-runner --generate-token

			# Output as JSON
			$ circleci runner resource-class create my-org/my-runner --json
		`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cliErr := cmdutil.RequireArgs(args, "namespace/name"); cliErr != nil {
				return cliErr
			}
			ctx := cmd.Context()
			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}
			return runResourceClassCreate(ctx, client, org, args[0], description, generateToken, jsonOut)
		},
	}

	cmdutil.AddOrgFlag(cmd, &org, cmdutil.OrgFlag{DefaultsToGitRemote: true})
	cmd.Flags().StringVar(&description, "description", "", "Human-readable description of the resource class")
	cmd.Flags().BoolVar(&generateToken, "generate-token", false,
		`also create a token for the resource class, nicknamed "default"`)
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)
	return cmd
}

type resourceClassCreateOutput struct {
	ID            string `json:"id"`
	ResourceClass string `json:"resource_class"`
	Description   string `json:"description"`
	TokenID       string `json:"token_id,omitempty"`
	Token         string `json:"token,omitempty"`
}

func runResourceClassCreate(ctx context.Context, client *apiclient.Client,
	org, resourceClass, description string, generateToken, jsonOut bool) error {
	iostream.ErrPrintf(ctx, "%s\n", runnerTermsNotice)

	orgID, err := cmdutil.ResolveOrgSlugOrID(ctx, client, org, "circleci runner resource-class create")
	if err != nil {
		return err
	}

	rc, err := client.CreateResourceClass(ctx, orgID, resourceClass, description)
	if err != nil {
		if httpcl.HasStatusCode(err, http.StatusNotFound) {
			return orgNotAccessibleErr(orgID)
		}
		if isAdminRequired(err) {
			return resourceClassCreateForbiddenErr(orgID, resourceClass)
		}
		return apiErr(err, resourceClass)
	}

	out := resourceClassCreateOutput{
		ID:            rc.ID,
		ResourceClass: rc.ResourceClass,
		Description:   rc.Description,
	}

	if generateToken {
		// Reference the class by the ID the API returned, and label the token with the
		// resource class it echoed back, so a server-side normalisation of the name cannot
		// attach the token to the wrong class.
		rcID, err := uuid.Parse(rc.ID)
		if err != nil {
			return tokenGenerationErr(err, out.ResourceClass)
		}
		tok, err := client.CreateRunnerTokenV3(ctx, rcID, defaultTokenNickname)
		if err != nil {
			return tokenGenerationErr(err, out.ResourceClass)
		}
		if tok.Token == "" {
			return tokenValueMissingErr(out.ResourceClass, tok.ID)
		}
		out.TokenID = tok.ID
		out.Token = tok.Token
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, out)
	}

	var md strings.Builder
	md.WriteString("# Created Resource Class\n")
	_, _ = fmt.Fprintf(&md, "- Resource Class: %s\n", out.ResourceClass)
	if out.Description != "" {
		_, _ = fmt.Fprintf(&md, "- Description: %s\n", out.Description)
	}
	_, _ = fmt.Fprintf(&md, "- ID: `%s`\n", out.ID)
	iostream.PrintMarkdown(ctx, md.String())

	// Printed outside the markdown block because PrintMarkdown wraps to the
	// terminal width when colour is on, which would break a long token value.
	if out.Token != "" {
		iostream.Printf(ctx, "\nToken (save this — it will not be shown again):\n%s\n", out.Token)
	}
	return nil
}

// --- resource-class update ---

func newResourceClassUpdateCmd() *cobra.Command {
	var description string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "update <resource-class>",
		Short: "Update a runner resource class",
		Annotations: map[string]string{
			"help:arguments": heredoc.Docf(`
				The resource class to update, as %[1]snamespace/name%[1]s where namespace is your
				organization name (for example, %[1]smy-org/my-runner%[1]s), or as its ID.
			`, "`"),
		},
		Long: heredoc.Doc(`
			Update a CircleCI runner resource class.

			Only the description can be changed. The resource class name and ID
			cannot be modified after creation.

			JSON fields: id, resource_class, description
		`),
		Example: heredoc.Doc(`
			# Update the description of a resource class
			$ circleci runner resource-class update my-org/my-runner --description "Linux amd64 runner"

			# Clear the description
			$ circleci runner resource-class update my-org/my-runner --description ""

			# Update a resource class by its ID
			$ circleci runner resource-class update 01234567-89ab-4cde-8f01-23456789abcd --description "ARM runner"

			# Update and output the result as JSON
			$ circleci runner resource-class update my-org/my-runner --description "ARM runner" --json
		`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cliErr := cmdutil.RequireArgs(args, "resource-class"); cliErr != nil {
				return cliErr
			}
			if !cmd.Flags().Changed("description") {
				return clierrors.New("runner.description_required", "Description required",
					"--description is required; use --description \"\" to clear the description.").
					WithExitCode(clierrors.ExitBadArguments)
			}
			ctx := cmd.Context()
			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}
			return runResourceClassUpdate(ctx, client, args[0], description, jsonOut)
		},
	}

	cmd.Flags().StringVar(&description, "description", "", "New description for the resource class (use \"\" to clear)")
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)
	return cmd
}

type resourceClassUpdateOutput struct {
	ID            string `json:"id"`
	ResourceClass string `json:"resource_class"`
	Description   string `json:"description"`
}

func runResourceClassUpdate(ctx context.Context, client *apiclient.Client,
	resourceClass, description string, jsonOut bool) error {
	rc, err := resolveResourceClass(ctx, client, resourceClass)
	if err != nil {
		return err
	}

	id, err := resourceClassUUID(rc)
	if err != nil {
		return err
	}

	updated, err := client.UpdateResourceClass(ctx, id, description)
	if err != nil {
		if httpcl.HasStatusCode(err, http.StatusNotFound) {
			return resourceClassNotFoundErr(rc.ResourceClass, false)
		}
		return apiErr(err, rc.ResourceClass)
	}

	out := resourceClassUpdateOutput{
		ID:            updated.ID,
		ResourceClass: updated.ResourceClass,
		Description:   updated.Description,
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, out)
	}

	var md strings.Builder
	md.WriteString("# Updated Resource Class\n")
	_, _ = fmt.Fprintf(&md, "- Resource Class: %s\n", out.ResourceClass)
	if out.Description != "" {
		_, _ = fmt.Fprintf(&md, "- Description: %s\n", out.Description)
	}
	_, _ = fmt.Fprintf(&md, "- ID: `%s`\n", out.ID)
	iostream.PrintMarkdown(ctx, md.String())
	return nil
}

// tokenGenerationErr reports a token failure that left the resource class behind.
// It borrows apiErr's status classification so a 401 still exits ExitAuthError and
// the server's own explanation still reaches the user.
func tokenGenerationErr(err error, resourceClass string) *clierrors.CLIError {
	classified := apiErr(err, resourceClass)
	suggestions := append([]string{
		fmt.Sprintf("Create the token separately: circleci runner token create %s --nickname %s",
			resourceClass, defaultTokenNickname),
	}, classified.Suggestions...)

	return clierrors.New("runner.token_generation_failed", "Token generation failed",
		fmt.Sprintf("Resource class %q was created, but generating its token failed.\n%s",
			resourceClass, strings.TrimSpace(classified.Message))).
		WithSuggestions(suggestions...).
		WithRef(classified.Ref).
		WithExitCode(classified.ExitCode)
}

// tokenValueMissingErr covers a token created without a value in the response.
// Exiting 0 would leave the user owning a live credential they can never see.
func tokenValueMissingErr(resourceClass, tokenID string) *clierrors.CLIError {
	return clierrors.New("runner.token_value_missing", "Token value not returned",
		fmt.Sprintf("Resource class %q was created and token %s was generated, but the API "+
			"did not return the token value. It cannot be retrieved later.", resourceClass, tokenID)).
		WithSuggestions(
			fmt.Sprintf("Delete the unusable token: circleci runner token delete %s --force", tokenID),
			fmt.Sprintf("Then create a replacement: circleci runner token create %s --nickname %s",
				resourceClass, defaultTokenNickname),
		).
		WithExitCode(clierrors.ExitAPIError)
}

// resourceClassCreateForbiddenErr reports the "not permitted" 403 from create. The caller is
// known to be a member of the org (a non-member gets a 404). The server sends the same 403
// whether they lack the admin role or the namespace belongs to a different org (see
// requireNamespaceOwnedBy in runner-admin), but the message names only the admin role so
// the CLI never confirms that a namespace is in use by another organization.
func resourceClassCreateForbiddenErr(orgID uuid.UUID, resourceClass string) *clierrors.CLIError {
	return clierrors.New("runner.create_forbidden", "Not permitted",
		fmt.Sprintf("Not permitted to create %q in organization %s. You do not have the admin "+
			"role in this organization.", resourceClass, orgID)).
		WithSuggestions(
			"Ask an organization admin to create it, or to grant you the admin role",
		).
		WithExitCode(clierrors.ExitAPIError)
}

// --- resource-class delete ---

func newResourceClassDeleteCmd() *cobra.Command {
	var force bool
	var jsonOut bool

	cmd := &cobra.Command{
		Use:     "delete <resource-class>",
		Aliases: []string{"rm"},
		Short:   "Delete a runner resource class",
		Annotations: map[string]string{
			"help:arguments": heredoc.Docf(`
				The resource class to delete, as %[1]snamespace/name%[1]s where namespace is your
				organization name (for example, %[1]smy-org/my-runner%[1]s), or as its ID.
			`, "`"),
			"destructiveHint": "true",
		},
		Long: heredoc.Doc(`
			Delete a runner resource class. Without --force it prompts, and fails while the
			resource class has tokens. --force skips the prompt and deletes its tokens too,
			so runners using them can no longer claim jobs. Required outside a terminal.

			JSON fields: id, resource_class
		`),
		Example: heredoc.Doc(`
			# Delete a resource class that has no tokens, after a confirmation prompt
			$ circleci runner resource-class delete my-org/my-runner

			# Delete it and its tokens; runners using them can no longer claim jobs
			$ circleci runner resource-class delete my-org/my-runner --force

			# Delete by ID in a script, with its tokens, and report what was deleted
			$ circleci runner resource-class delete 01234567-89ab-4cde-8f01-23456789abcd --force --json
		`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cliErr := cmdutil.RequireArgs(args, "resource-class"); cliErr != nil {
				return cliErr
			}
			ctx := cmd.Context()
			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}
			return runResourceClassDelete(ctx, client, args[0], force, jsonOut)
		},
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "also delete its tokens (runners using them can no longer claim jobs); skip the prompt")
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)
	return cmd
}

type resourceClassDeleteOutput struct {
	ID            string `json:"id"`
	ResourceClass string `json:"resource_class"`
}

func runResourceClassDelete(ctx context.Context, client *apiclient.Client,
	resourceClass string, force, jsonOut bool) error {
	// Resolve before confirming, so the prompt and every message name the
	// resource class by namespace/name even when it was given by ID, and an
	// unknown one fails without asking first.
	rc, err := resolveResourceClass(ctx, client, resourceClass)
	if err != nil {
		return err
	}
	resourceClass = rc.ResourceClass

	id, err := resourceClassUUID(rc)
	if err != nil {
		return err
	}

	// Not cmdutil.ConfirmOrForce: its shared suggestion offers --force as just
	// skipping the prompt, but here --force also deletes the tokens, and a
	// caller reading only the suggestions must not be steered into that.
	if !force {
		streams := iostream.Get(ctx)
		if !streams.IsInteractive() {
			return clierrors.New("runner.delete_requires_force", "Deletion requires --force",
				fmt.Sprintf("Deleting resource class %q needs confirmation, and there is no terminal to prompt in. "+
					"Outside a terminal it needs --force, which also deletes its tokens.", resourceClass)).
				WithSuggestions(
					fmt.Sprintf("Check for tokens first: circleci runner token list --resource-class %s", resourceClass),
					fmt.Sprintf("To delete it and its tokens, so runners using them can no longer claim jobs: circleci runner resource-class delete %s --force", resourceClass),
				).
				WithExitCode(clierrors.ExitCancelled)
		}
		if !streams.Confirm(ctx, fmt.Sprintf("Permanently delete resource class %q? (rejected if it has tokens)", resourceClass)) {
			return clierrors.New("runner.delete_aborted", "Deletion aborted",
				"Resource class deletion was not confirmed.").
				WithExitCode(clierrors.ExitCancelled)
		}
	}

	// Only --force cascades to the resource class's tokens, matching v0.
	// Confirming the prompt is consent to delete the resource class alone:
	// without --force runner-admin rejects the delete (409) while tokens remain.
	if err := client.DeleteResourceClass(ctx, id, force); err != nil {
		if httpcl.HasStatusCode(err, http.StatusConflict) {
			return resourceClassHasTokensErr(err, resourceClass, force)
		}
		return apiErr(err, resourceClass)
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, resourceClassDeleteOutput{
			ID:            rc.ID,
			ResourceClass: resourceClass,
		})
	}

	iostream.ErrPrintf(ctx, "%s Deleted resource class %s\n", iostream.SymbolOK(ctx), resourceClass)
	return nil
}

// resourceClassHasTokensErr explains runner-admin's 409 for a resource class
// delete. Remaining tokens are the only conflict runner-admin reports today,
// but the CLI cannot see which tokens exist or were deleted, so the message
// claims no more than that and quotes runner-admin's own reason when it gives
// one. The error id is carried to quote in a support request.
func resourceClassHasTokensErr(err error, resourceClass string, force bool) error {
	apiErr, parsed := apiclient.ParseError(err)
	reason := "It still has tokens."
	if parsed && apiErr.Title != "" {
		reason = "runner-admin: " + apiErr.Title
	}

	detail := fmt.Sprintf("Resource class %q was not deleted. %s", resourceClass, reason)
	suggestions := []string{
		fmt.Sprintf("List its tokens: circleci runner token list --resource-class %s", resourceClass),
		fmt.Sprintf("Or delete its tokens too, so runners using them can no longer claim jobs: circleci runner resource-class delete %s --force", resourceClass),
	}
	if force {
		// runner-admin deletes the tokens and then the resource class in
		// separate transactions, so the likeliest cause is a token created
		// between the two — one that is probably in use, so a blind retry
		// would revoke it too.
		detail = fmt.Sprintf("Resource class %q was not deleted, even with --force. %s\n"+
			"Its tokens may already have been deleted; a token created during the delete would cause this.", resourceClass, reason)
		suggestions = []string{
			fmt.Sprintf("List its tokens: circleci runner token list --resource-class %s", resourceClass),
			fmt.Sprintf("Retrying deletes every token it has, including any new one that may be in use: circleci runner resource-class delete %s --force", resourceClass),
		}
	}
	if parsed && apiErr.ID != "" {
		detail += "\nerror id: " + apiErr.ID
	}
	return clierrors.New("runner.delete_has_tokens", "Cannot delete resource class", detail).
		WithSuggestions(suggestions...).
		WithExitCode(clierrors.ExitAPIError)
}

// --- resolving a resource class ---

// isNamespaceName reports whether resourceClass is a fully qualified resource
// class: a non-empty namespace and name joined by a single "/".
func isNamespaceName(resourceClass string) bool {
	namespace, name, found := strings.Cut(resourceClass, "/")
	return found && namespace != "" && name != "" && !strings.Contains(name, "/")
}

// parseResourceClassRef checks, without calling the API, that resourceClass
// names a resource class either by its UUID or as namespace/name. isID
// reports which of the two it is.
func parseResourceClassRef(resourceClass string) (id uuid.UUID, isID bool, err error) {
	if id, err := uuid.Parse(resourceClass); err == nil {
		return id, true, nil
	}
	if isNamespaceName(resourceClass) {
		return uuid.Nil, false, nil
	}
	return uuid.Nil, false, clierrors.New("runner.malformed_resource_class", "Malformed resource class",
		fmt.Sprintf("%q is neither a namespace/name resource class nor a resource class ID.", resourceClass)).
		WithSuggestions(
			"Give the resource class as <namespace>/<name>, for example my-org/my-runner, or as its ID",
			"List available resource classes with: circleci runner resource-class list",
		).
		WithExitCode(clierrors.ExitBadArguments)
}

// resolveResourceClass looks up a resource class given either its UUID or its
// namespace/name.
func resolveResourceClass(ctx context.Context, client *apiclient.Client, resourceClass string) (*apiclient.ResourceClass, error) {
	id, isID, err := parseResourceClassRef(resourceClass)
	if err != nil {
		return nil, err
	}

	var rc *apiclient.ResourceClass
	if isID {
		rc, err = client.GetResourceClassByID(ctx, id)
	} else {
		rc, err = client.ResourceClassByName(ctx, resourceClass)
	}
	if err == nil {
		return rc, nil
	}

	if errors.Is(err, apiclient.ErrResourceClassNotFound) {
		return nil, resourceClassNotFoundErr(resourceClass, isID)
	}
	if httpcl.HasStatusCode(err, http.StatusNotFound) {
		return nil, runnerNotEnabledErr()
	}
	return nil, apiErr(err, resourceClass)
}

func resourceClassNotFoundErr(resourceClass string, isID bool) *clierrors.CLIError {
	// The API answers 404 both for a resource class that does not exist and for
	// one in an organization the caller is not a member of, so name both.
	msg := fmt.Sprintf("No runner resource class named %q, or it belongs to an organization "+
		"your token cannot access.", resourceClass)
	if isID {
		msg = fmt.Sprintf("No runner resource class with ID %q, or it belongs to an organization "+
			"your token cannot access.", resourceClass)
	}
	return clierrors.New("runner.not_found", "Not found", msg).
		WithSuggestions("List available resource classes with: circleci runner resource-class list").
		WithExitCode(clierrors.ExitNotFound)
}

// resourceClassUUID parses a resolved resource class's ID, which the write
// endpoints take as a UUID.
func resourceClassUUID(rc *apiclient.ResourceClass) (uuid.UUID, error) {
	id, err := uuid.Parse(rc.ID)
	if err != nil {
		return uuid.Nil, apiErr(err, rc.ResourceClass)
	}
	return id, nil
}
