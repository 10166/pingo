// Command gen-icons extracts the original PNG representations from AppIcon.icns.
// Run from the repository root with go run ./scripts/gen-icons.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/png"
	"log"
	"os"
)

func main() {
	data, err := os.ReadFile("assets/AppIcon.icns")
	if err != nil {
		log.Fatal(err)
	}
	if len(data) < 8 || string(data[:4]) != "icns" || int(binary.BigEndian.Uint32(data[4:])) != len(data) {
		log.Fatal("invalid ICNS header")
	}
	for _, target := range []struct {
		tag, path string
		size      int
	}{{"ic10", "assets/icon.png", 1024}, {"ic11", "cmd/pingo/tray_windows.png", 32}} {
		payload, err := extract(data[8:], target.tag)
		if err != nil {
			log.Fatal(err)
		}
		img, err := png.DecodeConfig(bytes.NewReader(payload))
		if err != nil || img.Width != target.size || img.Height != target.size {
			log.Fatalf("invalid %s PNG: %v", target.tag, err)
		}
		if err := os.WriteFile(target.path, payload, 0644); err != nil {
			log.Fatal(err)
		}
	}
}
func extract(data []byte, tag string) ([]byte, error) {
	for len(data) >= 8 {
		n := int(binary.BigEndian.Uint32(data[4:]))
		if n < 8 || n > len(data) {
			return nil, fmt.Errorf("invalid ICNS chunk length %d", n)
		}
		if string(data[:4]) == tag {
			return data[8:n], nil
		}
		data = data[n:]
	}
	return nil, fmt.Errorf("missing ICNS chunk %s", tag)
}
