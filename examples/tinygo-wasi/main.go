package main

import (
	"github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/examples/capabilities/capabilities"
	mono "github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/wasi/clocks/monotonic-clock"
	wall "github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/wasi/clocks/wall-clock"
	"github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/wasi/filesystem/preopens"
	fs "github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/wasi/filesystem/types"
	"github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/wasi/io/poll"
	"github.com/amritraj7237/wazero-components/examples/tinygo-wasi/bindings/wasi/random/random"
	"go.bytecodealliance.org/cm"
)

func init() {
	capabilities.Exports.Clocks = clocks
	capabilities.Exports.RandomBytes = func() cm.List[uint8] { return random.GetRandomBytes(32) }
	capabilities.Exports.RandomInteger = random.GetRandomU64
	capabilities.Exports.Filesystem = filesystem
}

func clocks() bool {
	now, resolution := wall.Now(), wall.Resolution()
	start := mono.Now()
	instant := mono.SubscribeInstant(start)
	defer instant.ResourceDrop()
	delay := mono.SubscribeDuration(1000)
	defer delay.ResourceDrop()
	delay.Block()
	ready := poll.Poll(cm.ToList([]poll.Pollable{instant, delay})).Slice()
	return now.Seconds != 0 && now.Nanoseconds < 1000000000 &&
		(resolution.Seconds != 0 || resolution.Nanoseconds != 0) &&
		mono.Resolution() > 0 && mono.Now() >= start && instant.Ready() &&
		len(ready) == 2 && ready[0] == 0 && ready[1] == 1
}

func filesystem() string {
	mounts := preopens.GetDirectories().Slice()
	if len(mounts) == 0 {
		return "no preopens"
	}
	root := mounts[0].F0
	defer root.ResourceDrop()
	directory := root.GetType()
	if value := directory.OK(); value == nil || *value != fs.DescriptorTypeDirectory {
		return "preopen is not a directory"
	}
	write := root.OpenAt(0, "hello.txt", 0, fs.DescriptorFlagsWrite)
	if code := write.Err(); code == nil || *code != fs.ErrorCodeReadOnly {
		return "write capability accepted"
	}
	outside := root.OpenAt(0, "../hidden.txt", 0, fs.DescriptorFlagsRead)
	if code := outside.Err(); code == nil || *code != fs.ErrorCodeNotPermitted {
		return "invalid path accepted"
	}
	opened := root.OpenAt(0, "hello.txt", 0, fs.DescriptorFlagsRead)
	file := opened.OK()
	if file == nil {
		return "file open failed"
	}
	defer file.ResourceDrop()
	flags := file.GetFlags()
	if value := flags.OK(); value == nil || *value != fs.DescriptorFlagsRead {
		return "incorrect file flags"
	}
	read := file.Read(64, 2)
	if value := read.OK(); value != nil && value.F1 {
		return mounts[0].F1 + ":" + string(value.F0.Slice())
	}
	return "file read failed"
}

func main() {}
