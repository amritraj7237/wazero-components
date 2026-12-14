package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	componentbinary "github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/types"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "wcrun:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	const usage = "usage: wcrun inspect FILE | wcrun FILE [--invoke 'name(JSON_ARGS)']"
	switch {
	case len(args) == 0, len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Fprintln(stdout, usage)
		return nil
	case args[0] == "inspect" && len(args) == 2:
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		component, err := componentbinary.Decode(data)
		if err != nil {
			return err
		}
		inspect(stdout, component, 0)
		return nil
	case len(args) != 1 && (len(args) != 3 || args[1] != "--invoke"):
		return errors.New(usage)
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	component, err := host.Load(data)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	instance, err := component.Instantiate(ctx, host.WASI(host.WASIConfig{Stdout: stdout, Stderr: stderr}))
	if err != nil {
		return err
	}
	defer instance.Close(context.WithoutCancel(ctx))
	if len(args) == 1 {
		decoded, err := componentbinary.Decode(data)
		if err != nil {
			return err
		}
		name := wasiRun(decoded)
		if name == "" {
			return errors.New("component does not export a WASI Preview 2 run interface")
		}
		value, err := instance.Call(ctx, name+"#run")
		if err != nil {
			return err
		}
		if result, ok := value.(types.Variant); ok && result.Case == "err" {
			return errors.New("WASI command returned an error result")
		}
		return nil
	}
	name, values, err := parseCall(args[2])
	if err != nil {
		return err
	}
	value, err := instance.Call(ctx, name, values...)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(value)
}

func parseCall(source string) (string, []any, error) {
	name, tail, ok := strings.Cut(strings.TrimSpace(source), "(")
	name = strings.TrimSpace(name)
	if !ok || name == "" || !strings.HasSuffix(tail, ")") {
		return "", nil, errors.New("expected name(JSON_ARGS)")
	}
	decoder := json.NewDecoder(strings.NewReader("[" + tail[:len(tail)-1] + "]"))
	decoder.UseNumber()
	var args []any
	if err := decoder.Decode(&args); err != nil {
		return "", nil, fmt.Errorf("invalid JSON arguments: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", nil, errors.New("unexpected data after arguments")
	}
	return name, args, nil
}

func wasiRun(c *componentbinary.Component) string {
	for _, s := range c.Sections {
		if s.ID != 11 {
			continue
		}
		for _, e := range s.Data.([]componentbinary.Binding) {
			if e.Sort == componentbinary.InstanceKind && strings.HasPrefix(e.Name, "wasi:cli/run@0.2.") {
				return e.Name
			}
		}
	}
	return ""
}

func inspect(out io.Writer, c *componentbinary.Component, level int) {
	prefix := strings.Repeat("  ", level)
	fmt.Fprintln(out, prefix+"component")
	for _, s := range c.Sections {
		fmt.Fprintf(out, "%s  0x%06x %-14s %d bytes", prefix, s.Offset, s.Name, s.Size)
		switch data := s.Data.(type) {
		case string:
			fmt.Fprintf(out, " %q", data)
		case []componentbinary.Binding:
			for _, b := range data {
				fmt.Fprintf(out, " %q", b.Name)
			}
		}
		fmt.Fprintln(out)
		if child, ok := s.Data.(*componentbinary.Component); ok {
			inspect(out, child, level+2)
		}
	}
}
