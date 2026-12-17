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

// Package orgoptout turns telemetry off for a user who belongs to an org that
// enforces the privacy opt-out — the "Third-party tracking" setting on the org's
// Privacy page, is_privacy_optout_enforced in the API.
//
// The check runs once per account (host and token), in the receive-telemetry
// subprocess, so its API calls never slow a command down. When it finds such an
// org it stores telemetry off in the user's config, exactly as
// `circleci setting set telemetry off` would, and from then on no command sends
// events at all.
package orgoptout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/bulkhead"
	"github.com/CircleCI-Public/circleci-cli/internal/config"
	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
)

// settingsParallelism bounds how many org settings are read at once. A user
// can belong to many orgs.
const settingsParallelism = 8

// Request is what the receive-telemetry subprocess needs to make the check: who
// to ask, as whom, and which config file to turn telemetry off in. The parent
// passes it on the subprocess's stdin, never in its environment or arguments.
type Request struct {
	Host    string `json:"host"`
	Token   string `json:"token,omitempty"`
	Version string `json:"version,omitempty"`
	// ConfigPath is the config file the invocation read. Empty means the
	// default location.
	ConfigPath string `json:"config_path,omitempty"`
}

// Checker makes the check. Its zero value uses the default state file and the
// real clock.
type Checker struct {
	// StatePath overrides the state file that records completed checks.
	StatePath string
	// Now overrides the clock.
	Now func() time.Time
}

// Allowed reports whether the invocation's events may be sent, running the
// check first if it has not yet completed for this account.
//
// When an org the user belongs to enforces the privacy opt-out, Allowed stores
// telemetry off in the user's config and returns false. When none does, it
// records the check as done and returns true; it is not repeated for the same
// host and token. When the check cannot finish — a network error, an API
// error, a timeout — nothing is recorded, the events are dropped, and the next
// invocation tries again: the commitment to an opted-out org is contractual,
// so an unknown answer must not send.
//
// Without a token, or with one the API rejects (401), there is no account to
// check, and the events are sent; a rejected token is checked again once it
// works.
func (ch Checker) Allowed(ctx context.Context, req Request) bool {
	if req.Token == "" {
		return true
	}
	// The API client logs through the context's streams, and the check runs
	// where there is no one to read them: in a detached subprocess.
	ctx = iostream.New(ctx, iostream.Options{
		In: strings.NewReader(""), Out: io.Discard, Err: io.Discard, Quiet: true,
	})

	statePath := ch.StatePath
	if statePath == "" {
		var err error
		if statePath, err = config.StatePath(); err != nil {
			return false
		}
	}
	now := time.Now
	if ch.Now != nil {
		now = ch.Now
	}

	key := accountKey(req.Host, req.Token)
	st, err := config.LoadState(ctx, statePath)
	if err != nil {
		return false
	}
	if !st.CheckedPrivacyOptoutAt(key).IsZero() {
		return true
	}

	client := apiclient.New(apiclient.Config{
		BaseURL: req.Host,
		Token:   req.Token,
		Version: req.Version,
	})
	optedOut, err := anyOrgOptedOut(ctx, client)
	switch {
	case httpcl.HasStatusCode(err, http.StatusUnauthorized):
		return true
	case err != nil:
		return false
	}
	if optedOut {
		if err := config.SetTelemetry(ctx, false, req.ConfigPath); err != nil {
			return false
		}
	}
	// Recorded either way. After an opt-out it is what stops the check running
	// again should the user turn telemetry back on themselves.
	_ = config.SaveState(ctx, statePath, func(s *config.State) error {
		s.SetCheckedPrivacyOptoutAt(key, now())
		return nil
	})
	return !optedOut
}

// errOptedOut stops the remaining settings reads once one org has answered.
var errOptedOut = errors.New("org enforces the privacy opt-out")

// anyOrgOptedOut reports whether any org the user belongs to enforces the
// privacy opt-out.
func anyOrgOptedOut(ctx context.Context, client *apiclient.Client) (bool, error) {
	orgs, err := client.ListOrgs(ctx)
	if err != nil {
		return false, err
	}
	ids := make([]uuid.UUID, 0, len(orgs))
	for _, o := range orgs {
		ids = append(ids, o.ID)
	}

	var found atomic.Bool
	err = bulkhead.Do(ctx, settingsParallelism, ids, func(id uuid.UUID, _ int) error {
		s, err := client.GetOrgSettings(ctx, id)
		switch {
		case err == nil && s.PrivacyOptoutEnforced:
			found.Store(true)
			return errOptedOut
		case err == nil || notVisible(err):
			// An org whose settings the user's role cannot read (403), or that
			// is gone (404), gives no answer to act on.
			return nil
		default:
			return err
		}
	})
	if found.Load() {
		return true, nil
	}
	return false, err
}

// notVisible reports whether err means the user cannot see the org's settings,
// as opposed to the question failing.
func notVisible(err error) bool {
	return errors.Is(err, apiclient.ErrOrgNotFound) ||
		httpcl.HasStatusCode(err, http.StatusNotFound, http.StatusForbidden)
}

// accountKey identifies an account in the state file without storing its
// token: a new login or a different token is a different account, and is
// checked again.
func accountKey(host, token string) string {
	sum := sha256.Sum256([]byte(token))
	return host + "#" + hex.EncodeToString(sum[:8])
}
