package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestCLI(t *testing.T) {
	for _, c := range []struct{ fixture, invocation, want string }{
		{"greet", `greet("नमस्ते")`, "\"Hello, नमस्ते\"\n"},
		{"add", "add(20,22)", "42\n"},
		{"wasi-hello", "", "Hello from WASI!\n"},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			args := []string{filepath.Join("..", "..", "testdata", c.fixture+".wasm")}
			if c.invocation != "" {
				args = append(args, "--invoke", c.invocation)
			}
			var output bytes.Buffer
			if err := run(args, &output, &output); err != nil {
				t.Fatal(err)
			}
			if output.String() != c.want {
				t.Fatalf("got %q, want %q", output.String(), c.want)
			}
		})
	}
}

func TestInspectAgainstWasmTools(t *testing.T) {
	tools, err := exec.LookPath("wasm-tools")
	if err != nil {
		t.Skip("install wasm-tools to compare normalized component structure")
	}
	files, err := filepath.Glob("../../testdata/*.wasm")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for i := 0; len(files) < 20; i++ {
		folder := t.TempDir()
		path := filepath.Join(folder, "input.wat")
		output := filepath.Join(folder, "input.wasm")
		// Vary the number of nested components and core modules.
		var source strings.Builder
		source.WriteString("(component\n")
		for n := 0; n < (i%4)+1; n++ {
			source.WriteString("(component\n")
		}
		for n := 0; n < (i%5)+1; n++ {
			fmt.Fprintf(&source, "(core module (func (result i32) i32.const %d))\n", i+n)
		}
		for n := 0; n < (i%4)+2; n++ {
			source.WriteString(")\n")
		}
		if err := os.WriteFile(path, []byte(source.String()), 0600); err != nil {
			t.Fatal(err)
		}
		if data, err := exec.CommandContext(ctx, tools, "parse", path, "-o", output).CombinedOutput(); err != nil {
			t.Fatalf("parse: %v (%s)", err, data)
		}
		files = append(files, output)
	}
	coreModules := regexp.MustCompile(`(?m)^\s*\(core module\b`)
	components := regexp.MustCompile(`(?m)^\s*\(component\b`)
	coreSections := regexp.MustCompile(`(?m)^\s*0x[0-9a-f]+\s+core-module\s`)
	componentHeaders := regexp.MustCompile(`(?m)^\s*component$`)
	for _, path := range files {
		expected, err := exec.CommandContext(ctx, tools, "print", path).Output()
		if err != nil {
			t.Fatal(err)
		}
		var actual bytes.Buffer
		if err := run([]string{"inspect", path}, &actual, &actual); err != nil {
			t.Fatal(err)
		}
		if len(components.FindAll(expected, -1)) != len(componentHeaders.FindAll(actual.Bytes(), -1)) ||
			len(coreModules.FindAll(expected, -1)) != len(coreSections.FindAll(actual.Bytes(), -1)) {
			t.Errorf("component and core module counts differ for %s\n%s\n%s", path, expected, actual.Bytes())
		}
	}
}
