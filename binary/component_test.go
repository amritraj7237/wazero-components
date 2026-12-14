package binary

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMalformedComponents(t *testing.T) {
	for _, bad := range [][]byte{
		nil, {0, 'a', 's', 'm', 1, 0, 0, 0},
		append(append([]byte{}, componentHeader...), 7, 8, 0),
		append(append([]byte{}, componentHeader...), 7, 0xff, 0xff, 0xff, 0xff, 0xff),
		append(append([]byte{}, componentHeader...), 7, 3, 1, 0x72, 0xff),
	} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("accepted malformed component %x", bad)
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(componentHeader)
	f.Add([]byte{})
	files, err := filepath.Glob("../testdata/*.wasm")
	if err != nil {
		f.Fatal(err)
	}
	for _, file := range files {
		bin, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(bin)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := Decode(data); err != nil {
			return
		}
	})
}
