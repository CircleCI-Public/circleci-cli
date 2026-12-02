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

package extsocket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// run accepts the first connection, closes the listener so no second client
// can connect, and reads one payload. It sends exactly one result.
func (l *Listener) run() {
	defer close(l.ended)

	conn, err := l.ln.Accept()
	_ = l.ln.Close()
	if err != nil {
		l.res <- readResult{err: ErrNoConnection}
		return
	}
	defer func() { _ = conn.Close() }()

	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		l.res <- readResult{err: ErrUnreadable}
		return
	}
	l.conn = conn
	l.mu.Unlock()

	// Reading one byte past maxPayload is enough to know the payload is too
	// long. The deferred Close then gives a blocked writer an error.
	data, err := io.ReadAll(io.LimitReader(conn, maxPayload+1))
	switch {
	case err != nil, len(data) > maxPayload:
		l.res <- readResult{err: ErrUnreadable}
	case len(data) == 0:
		l.res <- readResult{err: ErrNoPayload}
	default:
		p, err := decode(data)
		l.res <- readResult{payload: p, err: err}
	}
}

// Collect returns what the extension sent. It waits at most acceptWait for a
// client that has not connected, and at most collectDeadline for a read; ctx
// can only shorten that. A read still going at the deadline is ended.
//
// Errors are ErrNoConnection, ErrNoPayload or ErrUnreadable, and never carry
// any of the payload. A second call returns ErrNoConnection.
func (l *Listener) Collect(ctx context.Context) (Payload, error) {
	l.collectMu.Lock()
	defer l.collectMu.Unlock()
	if l.collected {
		return Payload{}, ErrNoConnection
	}
	l.collected = true

	ctx, cancel := context.WithTimeout(ctx, collectDeadline)
	defer cancel()
	deadline, _ := ctx.Deadline()

	// A client that has not connected by now gets acceptWait. This has no
	// effect once the goroutine has accepted.
	acceptBy := time.Now().Add(acceptWait)
	if acceptBy.After(deadline) {
		acceptBy = deadline
	}
	_ = l.ln.SetDeadline(acceptBy)

	select {
	case r := <-l.res:
		return r.payload, r.err
	case <-ctx.Done():
	}
	// The deadline passed or ctx ended: end a blocked accept or read.
	l.stop()
	_ = l.ln.SetDeadline(time.Now())
	r := <-l.res
	return r.payload, r.err
}

// unreadableError is ErrUnreadable with a fixed reason. The reason is never
// taken from a decoder error, which can quote the payload.
type unreadableError struct{ reason string }

func (e unreadableError) Error() string { return ErrUnreadable.Error() + ": " + e.reason }
func (e unreadableError) Is(target error) bool {
	return target == ErrUnreadable
}

// decode reads a single JSON object token by token, because encoding/json
// keeps the last of two equal keys silently. Only the top-level object and
// the attributes object are checked for duplicates; attribute values stay raw.
func decode(data []byte) (Payload, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := expectDelim(dec, '{', "payload is not an object"); err != nil {
		return Payload{}, err
	}
	var p Payload
	seen := map[string]bool{}
	for dec.More() {
		key, err := readKey(dec, seen)
		if err != nil {
			return Payload{}, err
		}
		switch key {
		case "version":
			var v *int
			if err := dec.Decode(&v); err != nil {
				return Payload{}, unreadableError{"version is not a whole number"}
			}
			if v == nil {
				return Payload{}, unreadableError{"version is null"}
			}
			p.Version = *v
		case "attributes":
			attrs, err := decodeAttributes(dec)
			if err != nil {
				return Payload{}, err
			}
			p.Attributes = attrs
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return Payload{}, unreadableError{"invalid JSON"}
			}
		}
	}
	if err := expectDelim(dec, '}', "invalid JSON"); err != nil {
		return Payload{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Payload{}, unreadableError{"text after the object"}
	}
	return p, nil
}

func decodeAttributes(dec *json.Decoder) (map[string]json.RawMessage, error) {
	if err := expectDelim(dec, '{', "attributes is not an object"); err != nil {
		return nil, err
	}
	attrs := map[string]json.RawMessage{}
	seen := map[string]bool{}
	for dec.More() {
		key, err := readKey(dec, seen)
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, unreadableError{"invalid JSON"}
		}
		attrs[key] = v
	}
	if err := expectDelim(dec, '}', "invalid JSON"); err != nil {
		return nil, err
	}
	return attrs, nil
}

func expectDelim(dec *json.Decoder, want json.Delim, reason string) error {
	tok, err := dec.Token()
	if err != nil {
		return unreadableError{"invalid JSON"}
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return unreadableError{reason}
	}
	return nil
}

// readKey reads an object key and rejects one already in seen.
func readKey(dec *json.Decoder, seen map[string]bool) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", unreadableError{"invalid JSON"}
	}
	key, ok := tok.(string)
	if !ok {
		return "", unreadableError{"invalid JSON"}
	}
	if seen[key] {
		return "", unreadableError{"duplicate key"}
	}
	seen[key] = true
	return key, nil
}
