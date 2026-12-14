# Contributing

Use Go 1.23 or newer and run `go vet ./...` and `go test ./...`.
Install `wasm-tools` and the Wasmtime CLI to run fixture and differential checks.
For each binary fixture, keep its source and regeneration command in the repository.
Keep changes to the binary decoder covered by corpus inputs or fuzz seeds.

The repository owner adds a DCO sign-off with `git commit -s` for commits
they personally certify.
