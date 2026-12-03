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

package cmdutil

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
)

// telemetryProps is the mutable set of extra properties RecordTelemetryNow adds
// to the command_invocation event. It is carried by the context, so a package
// that only ever receives a ctx can record a property without reaching for the
// running cobra command — which business logic packages must not do, since
// commands import them and never the reverse.
//
// Properties describe a single invocation, so each key is written at most once
// per run and a later write simply replaces an earlier one.
type telemetryProps struct {
	mu    sync.Mutex
	props map[string]any
}

func (p *telemetryProps) set(key string, value any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.props == nil {
		p.props = map[string]any{}
	}
	p.props[key] = value
}

// mergeInto copies the properties into dst under the lock, so RecordTelemetryNow
// never reads the map while another goroutine is writing it. A nil receiver — no
// property set in the context — merges nothing.
func (p *telemetryProps) mergeInto(dst map[string]any) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, value := range p.props {
		dst[key] = value
	}
}

// telemetryPropsKey carries the property set. WithTelemetry installs it, so
// there is no separate exported installer to forget.
type telemetryPropsKey struct{}

func getTelemetryProps(ctx context.Context) *telemetryProps {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(telemetryPropsKey{}).(*telemetryProps)
	return p
}

// SetTelemetryProp attaches an extra property to the current invocation that
// RecordTelemetryNow will include in the command_invocation event. It takes a
// ctx rather than the running command so that business logic packages can call
// it: commands import them and never the reverse, so they never hold the cobra
// command. A command that does hold one passes cmd.Context().
//
// WithTelemetry installs the property set, so a context without one has no
// sender either. Telemetry is best-effort, so recording a property under such a
// context — a bare context in a test, or business logic reached outside a
// command — drops it rather than failing, the same way RecordTelemetryNow drops
// the whole event when no sender is installed.
func SetTelemetryProp(ctx context.Context, key, value string) {
	if p := getTelemetryProps(ctx); p != nil {
		p.set(key, value)
	}
}

// reservedTelemetryKeys are the core command_invocation properties. The typed
// setters drop them, so a value a caller does not control, such as an
// extension's, cannot overwrite one. SetTelemetryProp and recordOutcome do not
// check it: they are the CLI's own writers.
var reservedTelemetryKeys = map[string]bool{
	"command":    true,
	"flags":      true,
	"exit_code":  true,
	"error_code": true,
	"app_name":   true,
	"agent":      true,
}

// SetInt attaches an integer property to the current invocation's
// command_invocation event. key must be a string literal at the call site.
// Zero is a value, not an absent one. Like SetTelemetryProp, it drops the value
// under a context without telemetry. A key that names a core property is dropped.
func SetInt(ctx context.Context, key string, value int) {
	if reservedTelemetryKeys[key] {
		return
	}
	if p := getTelemetryProps(ctx); p != nil {
		p.set(key, value)
	}
}

// SetBool attaches a boolean property. The same rules apply as for SetInt: key
// is a string literal, false is a value, and a context without telemetry drops
// it. A key that names a core property is dropped.
func SetBool(ctx context.Context, key string, value bool) {
	if reservedTelemetryKeys[key] {
		return
	}
	if p := getTelemetryProps(ctx); p != nil {
		p.set(key, value)
	}
}

// SetEnum attaches a string property that must be one of allowed. A value
// outside allowed, or an empty allowed, records nothing. key and allowed must
// be string literals at the call site. A context without telemetry drops the
// value. A key that names a core property is dropped.
func SetEnum(ctx context.Context, key, value string, allowed ...string) {
	if reservedTelemetryKeys[key] || !slices.Contains(allowed, value) {
		return
	}
	if p := getTelemetryProps(ctx); p != nil {
		p.set(key, value)
	}
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// SetUUID attaches a string property that must be a UUID in the form
// 8-4-4-4-12 hex digits, in either case. It records the lowercase form. Any
// other value records nothing. key must be a string literal at the call
// site. A context without telemetry drops the value. A key that names a core
// property is dropped.
func SetUUID(ctx context.Context, key, value string) {
	if reservedTelemetryKeys[key] || !uuidRE.MatchString(value) {
		return
	}
	if p := getTelemetryProps(ctx); p != nil {
		p.set(key, strings.ToLower(value))
	}
}

// SetHashedProp records the lowercase hex SHA-256 of value under key. It is for
// identifiers that analysis needs to join on but that must never be sent raw.
// An empty value records nothing.
func SetHashedProp(ctx context.Context, key, value string) {
	if value == "" {
		return
	}
	sum := sha256.Sum256([]byte(value))
	SetTelemetryProp(ctx, key, hex.EncodeToString(sum[:]))
}

// SetHashedID records the hash of id under key, as SetHashedProp does. A
// uuid.Nil, which an absent reference decodes to, records nothing.
func SetHashedID(ctx context.Context, key string, id uuid.UUID) {
	if id == uuid.Nil {
		return
	}
	SetHashedProp(ctx, key, id.String())
}

func DisableEverything(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations["everything"] = "disabled"
}

func IsEverythingDisabled(cmd *cobra.Command) bool {
	return cmd.Annotations["everything"] == "disabled"
}

func RecordTelemetry(cmd *cobra.Command) {
	if IsTelemetryDisabled(cmd) {
		return
	}

	if cmd.RunE == nil {
		return
	}

	currentRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		runErr := currentRunE(cmd, args)

		recordOutcome(cmd.Context(), runErr)
		RecordTelemetryNow(cmd)

		// Events are buffered until the sender is closed, and the root command's
		// PersistentPostRunE is what normally closes it. Cobra skips that hook when
		// RunE returns an error, so without this a failed command builds its event
		// and then discards it, losing exactly the runs most worth measuring. Close
		// is idempotent, so the success path still closes once, in the hook.
		if runErr != nil {
			_ = GetTelemetry(cmd.Context()).Close()
		}

		return runErr
	}
}

func RecordTelemetryForSubcommands(cmd *cobra.Command) {
	for _, c := range cmd.Commands() {
		RecordTelemetry(c)
		RecordTelemetryForSubcommands(c)
	}
}

func DisableTelemetry(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations["telemetry"] = "disabled"
}

func DisableTelemetryForSubcommands(cmd *cobra.Command) {
	for _, c := range cmd.Commands() {
		DisableTelemetry(c)
		DisableTelemetryForSubcommands(c)
	}
}

// IsTelemetryDisabled reports whether telemetry has been disabled for this
// specific command via DisableTelemetry (independent of the user's global
// telemetry preference).
func IsTelemetryDisabled(cmd *cobra.Command) bool {
	return cmd.Annotations["telemetry"] == "disabled"
}

func RecordTelemetryNow(cmd *cobra.Command) {
	ctx := cmd.Context()

	var flags []string
	cmd.Flags().Visit(func(f *pflag.Flag) {
		flags = append(flags, f.Name)
	})
	slices.Sort(flags)

	tc := GetTelemetry(ctx)
	if tc == nil {
		return
	}

	props := map[string]any{
		"command": cmd.CommandPath(),
		"flags":   strings.Join(flags, ","),
		// Overwritten by recordOutcome when the handler failed. Defaulting here
		// rather than there keeps the property on the events that never run a
		// handler at all — help and usage — where success is the only outcome.
		"exit_code": clierrors.ExitSuccess,
	}
	// The calling agent, per invocation. The agent user trait sticks to a user
	// after they stop using an agent, so it cannot say which calls an agent made.
	// Left out when no agent is detected, so the property means "an agent ran this".
	// Read straight from the context: GetAgentName panics when none is set, and
	// telemetry must never fail a command.
	if name, _ := ctx.Value(agentNameKey{}).(string); name != "" {
		props["agent"] = name
	}
	getTelemetryProps(ctx).mergeInto(props)

	_ = tc.Track("command_invocation", props)
}

// recordOutcome records how the invocation ended, so a command's usage can be
// told apart from its success. Both properties describe the error the handler
// returned; cmd/circleci/main.go reclassifies a few error kinds after Execute
// returns, which is past the point telemetry is recorded, so an error it rewrites
// is reported here under its original classification.
func recordOutcome(ctx context.Context, err error) {
	p := getTelemetryProps(ctx)
	if p == nil {
		return
	}

	exitCode, errorCode := classifyError(err)
	p.set("exit_code", exitCode)
	if errorCode != "" {
		p.set("error_code", errorCode)
	}
}

// classifyError reduces an error to the exit code it produces and its
// machine-readable code. A CLIError carries both already. Anything else escaped
// the structured error type, so it exits as a general error and is reported as
// unclassified — which is the signal that a handler needs a real code, not just
// a count of failures.
func classifyError(err error) (exitCode int, errorCode string) {
	if err == nil {
		return clierrors.ExitSuccess, ""
	}
	if cliErr, ok := errors.AsType[*clierrors.CLIError](err); ok {
		return cliErr.ExitCode, cliErr.Code
	}
	if exited, ok := errors.AsType[ExitStatusError](err); ok {
		return exited.ExitStatus(), exited.ErrorCode()
	}
	return clierrors.ExitGeneralError, unclassifiedErrorCode
}

// ExitStatusError is an error that ends the process with an exit status of its
// own rather than a CLIError's, such as an extension that exited non-zero.
// cmdutil cannot import the packages that return one, so it names the contract
// instead.
type ExitStatusError interface {
	error
	// ExitStatus is the status the process exits with.
	ExitStatus() int
	// ErrorCode is the machine-readable code telemetry records for it.
	ErrorCode() string
}

// unclassifiedErrorCode is the error code of an error that escaped the
// structured error type.
const unclassifiedErrorCode = "unclassified"
