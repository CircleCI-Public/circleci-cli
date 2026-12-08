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

package function_test

import (
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/internal/function"
)

func TestFlags(t *testing.T) {
	t.Run("A published descriptor yields its arguments", func(t *testing.T) {
		flags := function.Flags(map[string]any{
			"flags": []any{
				map[string]any{
					"name": "version", "type": "string", "default": "stable",
					"description": "Go version spec.",
				},
				// A bool default arrives typed from some publishers.
				map[string]any{"name": "cache", "type": "bool", "default": true},
				// JSON numbers decode as float64.
				map[string]any{"name": "retries", "type": "int", "default": float64(1000000)},
			},
		})
		assert.Check(t, cmp.DeepEqual(flags, []function.Flag{
			{Name: "version", Type: "string", Default: "stable", Description: "Go version spec."},
			{Name: "cache", Type: "bool", Default: "true"},
			{Name: "retries", Type: "int", Default: "1000000"},
		}))
	})

	t.Run("A default command contributes its arguments after the root's", func(t *testing.T) {
		flags := function.Flags(map[string]any{
			"default": "install",
			"flags":   []any{map[string]any{"name": "verbose", "type": "bool"}},
			"commands": map[string]any{
				"install": map[string]any{
					"default": "jdk",
					"flags":   []any{map[string]any{"name": "distribution", "type": "string"}},
					"commands": map[string]any{
						"jdk": map[string]any{
							"flags": []any{map[string]any{"name": "java-version", "type": "slice"}},
						},
					},
				},
				"uninstall": map[string]any{
					"flags": []any{map[string]any{"name": "purge", "type": "bool"}},
				},
			},
		})
		assert.Check(t, cmp.DeepEqual(flags, []function.Flag{
			{Name: "verbose", Type: "bool"},
			{Name: "distribution", Type: "string"},
			{Name: "java-version", Type: "slice"},
		}))
	})

	t.Run("Commands without a default contribute nothing", func(t *testing.T) {
		flags := function.Flags(map[string]any{
			"commands": map[string]any{
				"install": map[string]any{
					"flags": []any{map[string]any{"name": "distribution", "type": "string"}},
				},
			},
		})
		assert.Check(t, cmp.Len(flags, 0))
	})

	// The shape can differ between versions, so each of these must degrade
	// rather than error.
	for what, content := range map[string]map[string]any{
		"nil content":          nil,
		"no flags key":         {"name": "setup-go"},
		"flags is a string":    {"flags": "nope"},
		"entry not a map":      {"flags": []any{"version"}},
		"entry has no name":    {"flags": []any{map[string]any{"type": "string"}}},
		"name is not a string": {"flags": []any{map[string]any{"name": 42}}},
		"default is unknown":   {"default": "install", "commands": map[string]any{}},
		"commands is a list":   {"default": "install", "commands": []any{"install"}},
	} {
		t.Run(what, func(t *testing.T) {
			assert.Check(t, cmp.Len(function.Flags(content), 0))
		})
	}
}

func TestCommands(t *testing.T) {
	t.Run("Every command but the default is listed, as a step keyed by alias", func(t *testing.T) {
		cmds := function.Commands(map[string]any{
			"default": "install",
			"commands": map[string]any{
				"install": map[string]any{
					"flags": []any{map[string]any{"name": "node-version", "type": "string"}},
				},
				"install-packages": map[string]any{
					"description": "Install the project's dependencies.",
					"flags":       []any{map[string]any{"name": "cache", "type": "bool", "default": true}},
				},
				"cache": map[string]any{},
			},
		}, "node")
		assert.Check(t, cmp.DeepEqual(cmds, []function.Command{
			{Name: "cache", Step: "- node/cache", Flags: []function.Flag{}},
			{
				Name:        "install-packages",
				Description: "Install the project's dependencies.",
				Step:        "- node/install-packages",
				Flags:       []function.Flag{{Name: "cache", Type: "bool", Default: "true"}},
			},
		}))
	})

	t.Run("With no default every command is listed", func(t *testing.T) {
		cmds := function.Commands(map[string]any{
			"commands": map[string]any{"install-chrome": map[string]any{}, "start-xvfb": map[string]any{}},
		}, "browser-tools")
		assert.Check(t, cmp.DeepEqual(cmds, []function.Command{
			{Name: "install-chrome", Step: "- browser-tools/install-chrome", Flags: []function.Flag{}},
			{Name: "start-xvfb", Step: "- browser-tools/start-xvfb", Flags: []function.Flag{}},
		}))
	})

	for what, content := range map[string]map[string]any{
		"nil content":        nil,
		"no commands key":    {"name": "setup-go"},
		"commands is a list": {"commands": []any{"install"}},
		"command not a map":  {"commands": map[string]any{"install": "nope"}},
		"only a default":     {"default": "install", "commands": map[string]any{"install": map[string]any{}}},
	} {
		t.Run("An empty list for "+what, func(t *testing.T) {
			cmds := function.Commands(content, "fn")
			assert.Check(t, cmds != nil)
			assert.Check(t, cmp.Len(cmds, 0))
		})
	}
}

func TestOutputs(t *testing.T) {
	t.Run("A published descriptor yields its outputs", func(t *testing.T) {
		outputs := function.Outputs(map[string]any{
			"outputs": []any{
				map[string]any{
					"name": "digest", "type": "string", "secret": true,
					"description": "Digest of the pushed image.",
				},
				map[string]any{"name": "tags", "type": "list"},
				map[string]any{"name": "pushed", "type": "bool", "secret": false},
			},
		})
		assert.Check(t, cmp.DeepEqual(outputs, []function.Output{
			{Name: "digest", Type: "string", Description: "Digest of the pushed image.", Secret: true},
			{Name: "tags", Type: "list"},
			{Name: "pushed", Type: "bool"},
		}))
	})

	t.Run("The outputs of a command are not the function's", func(t *testing.T) {
		outputs := function.Outputs(map[string]any{
			"default": "build",
			"commands": map[string]any{
				"build": map[string]any{
					"outputs": []any{map[string]any{"name": "digest", "type": "string"}},
				},
			},
		})
		assert.Check(t, cmp.Len(outputs, 0))
	})

	for what, content := range map[string]map[string]any{
		"nil content":          nil,
		"no outputs key":       {"name": "setup-go"},
		"outputs is a string":  {"outputs": "nope"},
		"entry not a map":      {"outputs": []any{"digest"}},
		"entry has no name":    {"outputs": []any{map[string]any{"type": "string"}}},
		"entry has no type":    {"outputs": []any{map[string]any{"name": "digest"}}},
		"name is not a string": {"outputs": []any{map[string]any{"name": 42, "type": "string"}}},
		"type is not a string": {"outputs": []any{map[string]any{"name": "digest", "type": true}}},
	} {
		t.Run(what, func(t *testing.T) {
			assert.Check(t, cmp.Len(function.Outputs(content), 0))
		})
	}

	t.Run("A secret that is not a bool is not secret", func(t *testing.T) {
		outputs := function.Outputs(map[string]any{
			"outputs": []any{map[string]any{"name": "digest", "type": "string", "secret": "true"}},
		})
		assert.Check(t, cmp.DeepEqual(outputs, []function.Output{{Name: "digest", Type: "string"}}))
	})
}

// A function with no flags to show publishes a bare step, which has no key to
// rename.
func TestExampleStepBare(t *testing.T) {
	example := "functions:\n  setup-aws: github.com/circleci-functions/setup-aws@v0.1.1\njobs:\n  build:\n    steps:\n      - setup-aws\n"
	got := function.ExampleStep(map[string]any{"example": example}, "aws")
	assert.Check(t, cmp.Equal(got, "- aws\n"))
}
