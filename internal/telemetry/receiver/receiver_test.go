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

package receiver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/segmentio/analytics-go/v3"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/orgoptout"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakesegment"
)

const (
	writeKey    = "b4b250188e5994cf45e7b0e5"
	optedOutOrg = "b0000000-0000-4000-8000-00000000000a"
	allowedOrg  = "b0000000-0000-4000-8000-00000000000b"
)

func TestReceive_optoutCheck(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	// The fakes package cannot be imported here (it reaches this package through
	// the CLI), so serve the two endpoints the check calls. The token says which
	// org the user belongs to.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		member := allowedOrg
		if strings.Contains(r.Header.Get("Authorization"), "opted-out-member") {
			member = optedOutOrg
		}
		if r.URL.Path == "/api/v3/orgs" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"id": member, "attributes": map[string]any{"name": "o"}}},
				"page": map[string]any{},
			})
			return
		}
		enforced := r.URL.Path == "/api/v3/orgs/"+optedOutOrg+"/settings"
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"attributes": map[string]any{"is_privacy_optout_enforced": enforced},
		}})
	}))
	t.Cleanup(api.Close)

	// receive sends synchronously: it closes the Segment client, which flushes,
	// before it returns. So what the fake holds afterwards is all it will get.
	run := func(t *testing.T, payload any) []fakesegment.Batch {
		t.Helper()
		fs := fakesegment.New(ctx, writeKey)
		srv := httptest.NewServer(fs)
		t.Cleanup(srv.Close)
		t.Setenv(EnvWriteKey, writeKey)
		t.Setenv(EnvTelemetryEndpoint, srv.URL)

		body, err := json.Marshal(payload)
		assert.NilError(t, err)
		checker := orgoptout.Checker{StatePath: filepath.Join(t.TempDir(), "state.yml")}
		assert.NilError(t, receive(bytes.NewReader(body), checker))
		return fs.Batches()
	}
	events := []analytics.Track{{Event: "command_invocation", UserId: "u", Timestamp: time.Now()}}
	check := func(t *testing.T, token string) *orgoptout.Request {
		return &orgoptout.Request{
			Host:       api.URL,
			Token:      token,
			ConfigPath: filepath.Join(t.TempDir(), "config.yml"),
		}
	}

	t.Run("member of an org enforcing the opt-out gets nothing sent", func(t *testing.T) {
		batches := run(t, Payload{Events: events, OptoutCheck: check(t, "opted-out-member")})
		assert.Check(t, cmp.Len(batches, 0))
	})

	t.Run("member of an org allowing tracking is sent", func(t *testing.T) {
		batches := run(t, Payload{Events: events, OptoutCheck: check(t, "allowed-member")})
		assert.Assert(t, cmp.Len(batches, 1))
		assert.Check(t, cmp.Len(batches[0].Messages, 1))
	})

	t.Run("no check is sent", func(t *testing.T) {
		batches := run(t, Payload{Events: events})
		assert.Check(t, cmp.Len(batches, 1))
	})

	t.Run("bare event array from an earlier release is sent", func(t *testing.T) {
		batches := run(t, events)
		assert.Check(t, cmp.Len(batches, 1))
	})
}
