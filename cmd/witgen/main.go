package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/amritraj7237/wazero-components/witgen"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, input io.Reader, output, diagnostics io.Writer) error {
	fs := flag.NewFlagSet("witgen", flag.ContinueOnError)
	fs.SetOutput(diagnostics)
	pkg := fs.String("package", "bindings", "Go package name")
	world := fs.String("world", "", "WIT world name")
	destination := fs.String("o", "-", "output file, or - for stdout")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: witgen [-package name] [-world name] [-o file] [input.wit|component.wasm|input.json|-]")
	}
	path := fs.Arg(0)
	var data []byte
	var err error
	switch {
	case path == "" || path == "-":
		data, err = io.ReadAll(input)
	case strings.EqualFold(filepath.Ext(path), ".json"):
		data, err = os.ReadFile(path)
	default:
		data, err = witgen.ReadWIT(context.Background(), path)
	}
	if err != nil {
		return err
	}
	generated, err := witgen.Generate(data, witgen.Options{Package: *pkg, World: *world})
	if err != nil {
		return err
	}
	if *destination == "-" {
		_, err := output.Write(generated)
		return err
	}
	return os.WriteFile(*destination, generated, 0o644)
}
