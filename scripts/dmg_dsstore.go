//go:build ignore

// Pure-Go Apple .DS_Store writer for DMG Finder window layout (zero AppleScript, zero TCC prompts).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintf(os.Stderr, "usage: %s <mount_point> <bg_png_relpath> <volume_name>\n", os.Args[0])
		os.Exit(1)
	}
	mountPoint := os.Args[1]
	bgRelPath := os.Args[2] // e.g. ".background/dmg-bg.png"
	volName := os.Args[3]   // e.g. "PinGo"

	bgAlias, err := makeAliasRecord(mountPoint, bgRelPath, volName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "alias warning: %v\n", err)
	}

	var bgPicSection string
	if len(bgAlias) > 0 {
		bgPicSection = fmt.Sprintf(`	<key>backgroundType</key>
	<integer>2</integer>
	<key>backgroundImageAlias</key>
	<data>
%s	</data>
`, base64Lines(bgAlias))
	} else {
		bgPicSection = `	<key>backgroundType</key>
	<integer>1</integer>
	<key>backgroundColorRed</key>
	<real>0.955</real>
	<key>backgroundColorGreen</key>
	<real>0.968</real>
	<key>backgroundColorBlue</key>
	<real>0.992</real>
`
	}

	icvpXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>arrangeBy</key>
	<string>none</string>
	<key>backgroundColorBlue</key>
	<real>0.992</real>
	<key>backgroundColorGreen</key>
	<real>0.968</real>
	<key>backgroundColorRed</key>
	<real>0.955</real>
%s	<key>gridOffsetX</key>
	<real>0.0</real>
	<key>gridOffsetY</key>
	<real>0.0</real>
	<key>gridSpacing</key>
	<real>100.0</real>
	<key>iconSize</key>
	<real>108.0</real>
	<key>labelOnBottom</key>
	<true/>
	<key>scrollPositionX</key>
	<real>0.0</real>
	<key>scrollPositionY</key>
	<real>0.0</real>
	<key>showIconPreview</key>
	<true/>
	<key>showItemInfo</key>
	<false/>
	<key>textSize</key>
	<real>13.0</real>
	<key>viewOptionsVersion</key>
	<integer>1</integer>
</dict>
</plist>
`, bgPicSection)

	bwspXML := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>ContainerShowSidebar</key>
	<false/>
	<key>ShowPathbar</key>
	<false/>
	<key>ShowSidebar</key>
	<false/>
	<key>ShowStatusBar</key>
	<false/>
	<key>ShowTabView</key>
	<false/>
	<key>ShowToolbar</key>
	<false/>
	<key>WindowBounds</key>
	<string>{{240, 220}, {660, 400}}</string>
</dict>
</plist>
`

	bwspBin := toBinaryPlist(bwspXML)
	icvpBin := toBinaryPlist(icvpXML)

	var recs []dsRecord
	recs = append(recs,
		dsRecord{name: ".", typ: "bwsp", dataType: "blob", data: bwspBin},
		dsRecord{name: ".", typ: "icvp", dataType: "blob", data: icvpBin},
		dsRecord{name: ".", typ: "vSrn", dataType: "long", data: []byte{0, 0, 0, 1}},
		dsRecord{name: ".", typ: "vstl", dataType: "type", data: []byte("icnv")},
		dsRecord{name: ".background", typ: "Iloc", dataType: "blob", data: makeIloc(80, 560)},
		dsRecord{name: "Applications", typ: "Iloc", dataType: "blob", data: makeIloc(485, 200)},
		dsRecord{name: "PinGo.app", typ: "Iloc", dataType: "blob", data: makeIloc(175, 200)},
	)
	if len(bgAlias) > 0 {
		var bkgd [12]byte
		copy(bkgd[0:4], "PctB")
		binary.BigEndian.PutUint32(bkgd[4:8], uint32(len(bgAlias)))
		recs = append(recs,
			dsRecord{name: ".", typ: "BKGD", dataType: "blob", data: bkgd[:]},
			dsRecord{name: ".", typ: "pict", dataType: "blob", data: bgAlias},
		)
	}

	outBytes, err := encodeDSStore(recs)
	if err != nil {
		panic(err)
	}
	dsPath := filepath.Join(mountPoint, ".DS_Store")
	if err := os.WriteFile(dsPath, outBytes, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("Wrote %s (%d bytes)\n", dsPath, len(outBytes))
}

func toBinaryPlist(xmlStr string) []byte {
	cmd := exec.Command("/usr/bin/plutil", "-convert", "binary1", "-o", "-", "-")
	cmd.Stdin = bytes.NewBufferString(xmlStr)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "plutil warning (%v): %s\n", err, errBuf.String())
		return []byte(xmlStr)
	}
	return out.Bytes()
}

func makeIloc(x, y uint32) []byte {
	var b [16]byte
	binary.BigEndian.PutUint32(b[0:4], x)
	binary.BigEndian.PutUint32(b[4:8], y)
	binary.BigEndian.PutUint32(b[8:12], 0xffffffff)
	binary.BigEndian.PutUint32(b[12:16], 0xffff0000)
	return b[:]
}

func makeAliasRecord(mountPoint, relPath, _ string) ([]byte, error) {
	fullPath := filepath.Join(mountPoint, relPath)
	libCS, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_LAZY)
	if err != nil {
		return nil, err
	}
	var fsPathMakeRef func(path string, ref *byte, isDir *bool) int32
	var fsNewAliasMinimal func(target *byte, inAlias *uintptr) int16
	var getHandleSize func(h uintptr) int
	var hLock func(h uintptr)
	var disposeHandle func(h uintptr)

	purego.RegisterLibFunc(&fsPathMakeRef, libCS, "FSPathMakeRef")
	purego.RegisterLibFunc(&fsNewAliasMinimal, libCS, "FSNewAliasMinimal")
	purego.RegisterLibFunc(&getHandleSize, libCS, "GetHandleSize")
	purego.RegisterLibFunc(&hLock, libCS, "HLock")
	purego.RegisterLibFunc(&disposeHandle, libCS, "DisposeHandle")

	var ref [80]byte
	var isDir bool
	if rc := fsPathMakeRef(fullPath, &ref[0], &isDir); rc != 0 {
		return nil, fmt.Errorf("FSPathMakeRef(%q) failed: %d", fullPath, rc)
	}
	var aliasH uintptr
	if rc := fsNewAliasMinimal(&ref[0], &aliasH); rc != 0 || aliasH == 0 {
		return nil, fmt.Errorf("FSNewAliasMinimal failed: %d", rc)
	}
	defer disposeHandle(aliasH)

	sz := getHandleSize(aliasH)
	if sz <= 0 {
		return nil, fmt.Errorf("empty alias handle size %d", sz)
	}
	hLock(aliasH)
	ptr := *(*uintptr)(unsafe.Pointer(aliasH))
	raw := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), sz)
	out := make([]byte, sz)
	copy(out, raw)
	return out, nil
}

func base64Lines(data []byte) string {
	const tbl = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var enc bytes.Buffer
	for i := 0; i < len(data); i += 3 {
		b0 := data[i]
		var b1, b2 byte
		n := len(data) - i
		if n > 1 {
			b1 = data[i+1]
		}
		if n > 2 {
			b2 = data[i+2]
		}
		enc.WriteByte(tbl[b0>>2])
		enc.WriteByte(tbl[((b0&3)<<4)|(b1>>4)])
		if n > 1 {
			enc.WriteByte(tbl[((b1&15)<<2)|(b2>>6)])
		} else {
			enc.WriteByte('=')
		}
		if n > 2 {
			enc.WriteByte(tbl[b2&63])
		} else {
			enc.WriteByte('=')
		}
	}
	s := enc.String()
	var out bytes.Buffer
	for i := 0; i < len(s); i += 68 {
		end := i + 68
		if end > len(s) {
			end = len(s)
		}
		out.WriteString("\t" + s[i:end] + "\n")
	}
	return out.String()
}

type dsRecord struct {
	name     string
	typ      string
	dataType string
	data     []byte
}

func encodeDSStore(recs []dsRecord) ([]byte, error) {
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].name != recs[j].name {
			return recs[i].name < recs[j].name
		}
		return recs[i].typ < recs[j].typ
	})

	var leaf bytes.Buffer
	binary.Write(&leaf, binary.BigEndian, uint32(0))
	binary.Write(&leaf, binary.BigEndian, uint32(len(recs)))
	for _, r := range recs {
		u16 := utf16.Encode([]rune(r.name))
		binary.Write(&leaf, binary.BigEndian, uint32(len(u16)))
		for _, ch := range u16 {
			binary.Write(&leaf, binary.BigEndian, ch)
		}
		leaf.WriteString(r.typ[:4])
		leaf.WriteString(r.dataType[:4])
		switch r.dataType {
		case "blob":
			binary.Write(&leaf, binary.BigEndian, uint32(len(r.data)))
			leaf.Write(r.data)
		case "type", "long":
			leaf.Write(r.data[:4])
		}
	}

	var super bytes.Buffer
	binary.Write(&super, binary.BigEndian, uint32(2))
	binary.Write(&super, binary.BigEndian, uint32(0))
	binary.Write(&super, binary.BigEndian, uint32(len(recs)))
	binary.Write(&super, binary.BigEndian, uint32(1))
	binary.Write(&super, binary.BigEndian, uint32(4096))

	leafPow := uint32(12)
	for (uint32(1) << leafPow) < uint32(leaf.Len()) {
		leafPow++
	}
	leafBlkSize := uint32(1) << leafPow

	var dir bytes.Buffer
	binary.Write(&dir, binary.BigEndian, uint32(3))
	binary.Write(&dir, binary.BigEndian, uint32(0))
	binary.Write(&dir, binary.BigEndian, uint32(0x1000)|12)
	binary.Write(&dir, binary.BigEndian, uint32(0x0020)|5)
	binary.Write(&dir, binary.BigEndian, uint32(0x2000)|leafPow)
	for i := 0; i < 253; i++ {
		binary.Write(&dir, binary.BigEndian, uint32(0))
	}
	binary.Write(&dir, binary.BigEndian, uint32(1))
	dir.WriteByte(4)
	dir.WriteString("DSDB")
	binary.Write(&dir, binary.BigEndian, uint32(1))
	for i := 0; i < 32; i++ {
		binary.Write(&dir, binary.BigEndian, uint32(0))
	}

	totalFileSize := 4 + 0x2000 + int(leafBlkSize)
	buf := make([]byte, totalFileSize)
	binary.BigEndian.PutUint32(buf[0:4], 1)
	copy(buf[4:8], "Bud1")
	binary.BigEndian.PutUint32(buf[8:12], 0x1000)
	binary.BigEndian.PutUint32(buf[12:16], 0x1000)
	binary.BigEndian.PutUint32(buf[16:20], 0x1000)
	copy(buf[0x24:], super.Bytes())
	copy(buf[0x1004:], dir.Bytes())
	copy(buf[0x2004:], leaf.Bytes())
	return buf, nil
}
