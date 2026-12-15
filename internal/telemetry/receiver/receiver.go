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
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/segmentio/analytics-go/v3"

	"github.com/CircleCI-Public/circleci-cli/internal/orgoptout"
)

const (
	// EnvWriteKey configures the write key for the telemetry client.
	EnvWriteKey = "__CIRCLE_TELEMETRY_WRITE_KEY"
	// EnvTelemetryEndpoint configures the endpoint for the telemetry client.
	EnvTelemetryEndpoint = "__CIRCLE_TELEMETRY_ENDPOINT"

	// shutdownTimeout bounds how long Close keeps retrying a failed upload.
	shutdownTimeout = 5 * time.Second

	// optoutCheckTimeout bounds the privacy opt-out check, which reads the
	// settings of every org the user belongs to. Running out of time drops the
	// events, as any check that cannot finish does, and the next invocation
	// tries again.
	optoutCheckTimeout = 30 * time.Second
)

// Payload is what the CLI writes to this subprocess's stdin: the buffered events
// and what the privacy opt-out check needs.
type Payload struct {
	Events []analytics.Track `json:"events"`
	// OptoutCheck, when set, identifies the account the invocation ran as. The
	// events are sent only if orgoptout allows it.
	OptoutCheck *orgoptout.Request `json:"optout_check,omitempty"`
}

// Receive reads a Payload from in and forwards its events to Segment, unless
// the privacy opt-out check withholds them. A bare JSON array of events, the form
// earlier releases wrote, is still accepted: a parent and child of different
// versions can meet while the binary is being replaced.
func Receive(in io.Reader) error {
	return receive(in, orgoptout.Checker{})
}

func receive(in io.Reader, checker orgoptout.Checker) (err error) {
	writeKey := os.Getenv(EnvWriteKey)
	endpoint := os.Getenv(EnvTelemetryEndpoint)

	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	var payload Payload
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '[' {
		err = json.Unmarshal(trimmed, &payload.Events)
	} else {
		err = json.Unmarshal(data, &payload)
	}
	if err != nil {
		return err
	}
	messages := payload.Events

	if payload.OptoutCheck != nil {
		ctx, cancel := context.WithTimeout(context.Background(), optoutCheckTimeout)
		allowed := checker.Allowed(ctx, *payload.OptoutCheck)
		cancel()
		if !allowed {
			return nil
		}
	}

	if writeKey == "" {
		return errors.New("write key is required")
	}
	c, err := analytics.NewWithConfig(writeKey, analytics.Config{
		Endpoint: endpoint,
		// We Close straight after enqueueing, so every retry happens during
		// shutdown. The library's 75s default would leave this detached process
		// (and its working directory, which Windows then cannot delete) around
		// for over a minute whenever Segment is unreachable.
		ShutdownTimeout: shutdownTimeout,
	})
	if err != nil {
		return fmt.Errorf("failed to create segment client: %w", err)
	}

	defer func() {
		cerr := c.Close()
		if err == nil {
			err = cerr
		}
	}()

	for _, m := range messages {
		err := c.Enqueue(m)
		if err != nil {
			return err
		}
	}

	return nil
}
