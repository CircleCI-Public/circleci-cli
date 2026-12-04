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

package extension

import (
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestErrExitedCLIError(t *testing.T) {
	t.Run("suggests feedback naming the extension", func(t *testing.T) {
		e := (&ErrExited{Name: "ci", Code: 3}).CLIError()
		assert.Assert(t, e != nil)
		assert.Check(t, cmp.Equal(e.Message, "The ci extension exited with code 3."))
		assert.Check(t, cmp.Equal(e.ExitCode, 3))
		assert.Check(t, cmp.Len(e.Suggestions, 1))
		assert.Check(t, cmp.Contains(e.Suggestions[0], `circleci feedback --tool "ci"`))
	})

	for name, e := range map[string]*ErrExited{
		"killed by a signal": {Name: "ci", Code: -1},
		"interrupted":        {Name: "ci", Code: 130},
		"unnamed":            {Code: 3},
	} {
		t.Run("nothing to report when "+name, func(t *testing.T) {
			assert.Check(t, e.CLIError() == nil)
		})
	}
}
