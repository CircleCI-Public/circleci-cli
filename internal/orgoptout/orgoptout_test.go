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

package orgoptout_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/internal/config"
	"github.com/CircleCI-Public/circleci-cli/internal/orgoptout"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

const (
	optedOutOrg = "b0000000-0000-4000-8000-00000000000a"
	allowedOrg  = "b0000000-0000-4000-8000-00000000000b"
	hiddenOrg   = "b0000000-0000-4000-8000-00000000000c"
)

type paths struct {
	config string
	state  string
}

func newPaths(t *testing.T) paths {
	t.Helper()
	dir := t.TempDir()
	return paths{config: filepath.Join(dir, "config.yml"), state: filepath.Join(dir, "state.yml")}
}

func (p paths) checker() orgoptout.Checker { return orgoptout.Checker{StatePath: p.state} }

func (p paths) request(host string) orgoptout.Request {
	return orgoptout.Request{Host: host, Token: fakes.DefaultToken, ConfigPath: p.config}
}

// telemetryStored reports the telemetry setting stored in the config file, and
// whether one is stored at all.
func telemetryStored(t *testing.T, p paths) (enabled, stored bool) {
	t.Helper()
	if _, err := os.Stat(p.config); os.IsNotExist(err) {
		return false, false
	}
	cfg, err := config.Load(context.Background(), p.config, false)
	assert.NilError(t, err)
	return cfg.IsTelemetry(), true
}

func TestChecker_Allowed(t *testing.T) {
	ctx := context.Background()

	t.Run("member of an org enforcing the opt-out has telemetry turned off", func(t *testing.T) {
		fake := fakes.NewCircleCI(t)
		fake.AddOrg(allowedOrg, "gh/allowed", "allowed", "github")
		fake.AddOrg(optedOutOrg, "gh/optedout", "optedout", "github")
		fake.SetOrgSettings(allowedOrg, map[string]any{"is_privacy_optout_enforced": false})
		fake.SetOrgSettings(optedOutOrg, map[string]any{"is_privacy_optout_enforced": true})
		p := newPaths(t)

		assert.Check(t, !p.checker().Allowed(ctx, p.request(fake.URL())))
		enabled, stored := telemetryStored(t, p)
		assert.Check(t, stored)
		assert.Check(t, !enabled)
	})

	t.Run("member of no such org keeps telemetry", func(t *testing.T) {
		fake := fakes.NewCircleCI(t)
		fake.AddOrg(allowedOrg, "gh/allowed", "allowed", "github")
		fake.SetOrgSettings(allowedOrg, map[string]any{"is_privacy_optout_enforced": false})
		p := newPaths(t)

		assert.Check(t, p.checker().Allowed(ctx, p.request(fake.URL())))
		_, stored := telemetryStored(t, p)
		assert.Check(t, !stored, "the config should not be touched")
	})

	t.Run("orgs whose settings cannot be read do not count", func(t *testing.T) {
		const forbiddenOrg = "b0000000-0000-4000-8000-00000000000d"
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/orgs":
				_, _ = w.Write([]byte(`{"data":[` +
					`{"id":"` + hiddenOrg + `","attributes":{"name":"h"}},` +
					`{"id":"` + forbiddenOrg + `","attributes":{"name":"f"}},` +
					`{"id":"` + allowedOrg + `","attributes":{"name":"a"}}],"page":{}}`))
			case "/api/v3/orgs/" + hiddenOrg + "/settings":
				http.NotFound(w, r)
			case "/api/v3/orgs/" + forbiddenOrg + "/settings":
				http.Error(w, `{"message":"forbidden"}`, http.StatusForbidden)
			default:
				_, _ = w.Write([]byte(`{"data":{"attributes":{"is_privacy_optout_enforced":false}}}`))
			}
		}))
		t.Cleanup(api.Close)
		p := newPaths(t)

		assert.Check(t, p.checker().Allowed(ctx, p.request(api.URL)))
		_, stored := telemetryStored(t, p)
		assert.Check(t, !stored)
	})

	t.Run("a rejected token is sent, and checked again next time", func(t *testing.T) {
		fake := fakes.NewCircleCI(t)
		fake.AddOrg(optedOutOrg, "gh/optedout", "optedout", "github")
		fake.SetOrgSettings(optedOutOrg, map[string]any{"is_privacy_optout_enforced": true})
		p := newPaths(t)

		req := p.request(fake.URL())
		req.Token = "not-a-valid-token"
		assert.Check(t, p.checker().Allowed(ctx, req))
		assert.Check(t, !p.checker().Allowed(ctx, p.request(fake.URL())),
			"the same state must not mark a working token as checked")
	})

	t.Run("no token is not checked", func(t *testing.T) {
		p := newPaths(t)
		req := p.request("http://127.0.0.1:1")
		req.Token = ""
		assert.Check(t, p.checker().Allowed(ctx, req))
	})
}

func TestChecker_Allowed_once(t *testing.T) {
	ctx := context.Background()

	// Counts list calls and serves one org whose setting can be flipped.
	var lists atomic.Int32
	var enforced atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/orgs":
			lists.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"id":"` + allowedOrg + `","attributes":{"name":"o"}}],"page":{}}`))
		case "/api/v3/orgs/" + allowedOrg + "/settings":
			body := `{"data":{"attributes":{"is_privacy_optout_enforced":false}}}`
			if enforced.Load() {
				body = `{"data":{"attributes":{"is_privacy_optout_enforced":true}}}`
			}
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(api.Close)

	t.Run("a completed check is not repeated for the same account", func(t *testing.T) {
		p := newPaths(t)
		ch := p.checker()
		assert.Check(t, ch.Allowed(ctx, p.request(api.URL)))
		before := lists.Load()

		// Even if the setting changes later, the same account is not asked again.
		enforced.Store(true)
		t.Cleanup(func() { enforced.Store(false) })
		assert.Check(t, ch.Allowed(ctx, p.request(api.URL)))
		assert.Check(t, cmp.Equal(lists.Load(), before))
	})

	t.Run("a new token is checked again", func(t *testing.T) {
		p := newPaths(t)
		ch := p.checker()
		assert.Check(t, ch.Allowed(ctx, p.request(api.URL)))

		enforced.Store(true)
		t.Cleanup(func() { enforced.Store(false) })
		req := p.request(api.URL)
		req.Token = "another-token"
		assert.Check(t, !ch.Allowed(ctx, req))
	})

	t.Run("after turning telemetry off, the user turning it back on is respected", func(t *testing.T) {
		p := newPaths(t)
		ch := p.checker()
		enforced.Store(true)
		t.Cleanup(func() { enforced.Store(false) })
		assert.Check(t, !ch.Allowed(ctx, p.request(api.URL)))

		assert.NilError(t, config.SetTelemetry(ctx, true, p.config))
		assert.Check(t, ch.Allowed(ctx, p.request(api.URL)))
		enabled, _ := telemetryStored(t, p)
		assert.Check(t, enabled)
	})
}

func TestChecker_Allowed_unknown(t *testing.T) {
	ctx := context.Background()

	var failing atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v3/orgs":
			_, _ = w.Write([]byte(`{"data":[{"id":"` + allowedOrg + `","attributes":{"name":"o"}}],"page":{}}`))
		default:
			_, _ = w.Write([]byte(`{"data":{"attributes":{"is_privacy_optout_enforced":false}}}`))
		}
	}))
	t.Cleanup(api.Close)

	t.Run("an API error drops the events and is retried next time", func(t *testing.T) {
		p := newPaths(t)
		ch := p.checker()
		failing.Store(true)
		assert.Check(t, !ch.Allowed(ctx, p.request(api.URL)))
		_, stored := telemetryStored(t, p)
		assert.Check(t, !stored, "an unknown answer must not turn telemetry off")

		failing.Store(false)
		assert.Check(t, ch.Allowed(ctx, p.request(api.URL)))
	})

	t.Run("a cancelled context drops the events", func(t *testing.T) {
		p := newPaths(t)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		assert.Check(t, !p.checker().Allowed(cctx, p.request(api.URL)))
	})
}
