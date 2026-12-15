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

package acceptance_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/poll"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/telemetry"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakesegment"
)

const (
	optOutOrgID  = "d0000000-0000-4000-8000-00000000000a"
	allowedOrgID = "d0000000-0000-4000-8000-00000000000b"
)

// TestTelemetry_PrivacyOptOut checks that a user who belongs to an org that
// enforces the privacy opt-out ("Third-party tracking" on the org's Privacy
// page) has telemetry turned off in their config, and that no event is sent on
// the way, while a user of other orgs keeps sending.
func TestTelemetry_PrivacyOptOut(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	// newEnv returns an environment with telemetry on, logged in to a fake whose
	// user belongs to the given orgs, and the Segment fake its events go to.
	newEnv := func(t *testing.T, orgs map[string]bool) (*testenv.TestEnv, *fakesegment.Service) {
		t.Helper()
		fake := fakes.NewCircleCI(t, testToken)
		for id, enforced := range orgs {
			fake.AddOrg(id, "gh/"+id[len(id)-2:], "org", "github")
			fake.SetOrgSettings(id, map[string]any{"is_privacy_optout_enforced": enforced})
		}

		fs := fakesegment.New(ctx, telemetry.SegmentKey)
		fsSrv := httptest.NewServer(fs)
		t.Cleanup(fsSrv.Close)

		env := testenv.New(t)
		env.Telemetry = true
		env.Token = testToken
		env.CircleCIURL = fake.URL()
		env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL
		env.Extra["XDG_STATE_HOME"] = t.TempDir()
		return env, fs
	}
	run := func(t *testing.T, env *testenv.TestEnv, args ...string) binary.CLIResult {
		t.Helper()
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    args,
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		return result
	}
	noInvocations := func(t *testing.T, fs *fakesegment.Service) {
		t.Helper()
		for _, batch := range fs.Batches() {
			for _, msg := range batch.Messages {
				assert.Check(t, msg.Event != "command_invocation", "an event was sent for an opted-out user")
			}
		}
	}

	t.Run("member of no opted-out org keeps sending", func(t *testing.T) {
		env, fs := newEnv(t, map[string]bool{allowedOrgID: false})
		run(t, env, "setting", "list")
		waitForInvocations(t, fs, 1)
	})

	t.Run("member of an opted-out org has telemetry turned off", func(t *testing.T) {
		env, fs := newEnv(t, map[string]bool{allowedOrgID: false, optOutOrgID: true})
		run(t, env, "setting", "list")

		// The subprocess turns telemetry off before it would send, so once the
		// config says so there is nothing left for it to send.
		cfgPath := filepath.Join(env.ConfigDir(), "circleci", "config.yml")
		poll.WaitOn(t, func(poll.LogT) poll.Result {
			data, err := os.ReadFile(cfgPath) //#nosec:G304 // test-owned path
			if err != nil || !strings.Contains(string(data), "telemetry: false") {
				return poll.Continue("waiting for telemetry to be turned off")
			}
			return poll.Success()
		})
		noInvocations(t, fs)

		t.Run("and the setting shows it", func(t *testing.T) {
			result := run(t, env, "setting", "list", "--json")
			assert.Check(t, cmp.Contains(result.Stdout, `"telemetry":false`))
			noInvocations(t, fs)
		})
	})
}
