package main

import "github.com/amritraj7237/wazero-components/examples/tinygo/bindings/example/bridge/guest"

func init() {
	guest.Exports.Run = func(value uint32) uint32 {
		return guest.Double(value) + 1
	}
}

func main() {}
