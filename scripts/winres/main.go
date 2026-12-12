// winres 生成 Windows exe 的资源（图标、版本信息、清单），写成 Go 链接器认的 .syso，
// 顺带输出安装包用的 .ico。只用标准库，scripts/release-windows.sh 调用：
//
//	go run ./scripts/winres -out rsrc_windows_amd64.syso -ico icon.ico -version 0.2.3 \
//	    -desc "语泡 LingoBubble" -company "…" 16.png 32.png 48.png 256.png
//
// 图标各尺寸都用 PNG 存（Vista 起都认）。
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	rtManifest  = 24
	langZhCN    = 0x0804
)

const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    </windowsSettings>
  </application>
</assembly>
`

type icon struct {
	w, h int
	data []byte
}

func main() {
	out := flag.String("out", "rsrc_windows_amd64.syso", "输出的 .syso")
	arch := flag.String("arch", "amd64", "amd64 / arm64 / 386")
	ico := flag.String("ico", "", "另外输出一份 .ico（安装包用）")
	ver := flag.String("version", "0.0.0", "版本号 x.y.z")
	desc := flag.String("desc", "", "文件说明")
	product := flag.String("product", "", "产品名（默认同文件说明）")
	company := flag.String("company", "", "公司")
	copyright := flag.String("copyright", "", "版权")
	orig := flag.String("orig", "", "原始文件名")
	flag.Parse()
	if *product == "" {
		*product = *desc
	}

	var icons []icon
	for _, p := range flag.Args() {
		b, err := os.ReadFile(p)
		if err != nil {
			log.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			log.Fatalf("%s 不是 PNG：%v", p, err)
		}
		icons = append(icons, icon{cfg.Width, cfg.Height, b})
	}
	if len(icons) == 0 {
		log.Fatal("至少给一张 PNG 图标")
	}

	if *ico != "" {
		if err := os.WriteFile(*ico, icoFile(icons), 0o644); err != nil {
			log.Fatal(err)
		}
	}

	// 资源：类型 → ID → 语言 → 数据
	res := map[int]map[int][]byte{
		rtGroupIcon: {1: groupIcon(icons)},
		rtVersion: {1: versionInfo(*ver, map[string]string{
			"CompanyName":      *company,
			"FileDescription":  *desc,
			"FileVersion":      *ver,
			"LegalCopyright":   *copyright,
			"OriginalFilename": *orig,
			"ProductName":      *product,
			"ProductVersion":   *ver,
		})},
		rtManifest: {1: []byte(manifest)},
	}
	res[rtIcon] = map[int][]byte{}
	for i, ic := range icons {
		res[rtIcon][i+1] = ic.data
	}
	// 机器类型、数据项用的重定位类型（相对映像基址的 32 位地址）
	archs := map[string][2]uint16{"amd64": {0x8664, 3}, "arm64": {0xAA64, 2}, "386": {0x014C, 7}}
	a, ok := archs[*arch]
	if !ok {
		log.Fatalf("不认识的架构 %q", *arch)
	}
	machine, relType := a[0], a[1]
	if err := os.WriteFile(*out, coff(res, machine, relType), 0o644); err != nil {
		log.Fatal(err)
	}
}

func le(w *bytes.Buffer, vs ...any) {
	for _, v := range vs {
		_ = binary.Write(w, binary.LittleEndian, v)
	}
}

// icoFile：.ico 文件，每个尺寸一项，数据直接是 PNG。
func icoFile(icons []icon) []byte {
	var b bytes.Buffer
	le(&b, uint16(0), uint16(1), uint16(len(icons)))
	off := 6 + 16*len(icons)
	for _, ic := range icons {
		le(&b, dim(ic.w), dim(ic.h), uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(ic.data)), uint32(off))
		off += len(ic.data)
	}
	for _, ic := range icons {
		b.Write(ic.data)
	}
	return b.Bytes()
}

// dim：图标目录里的宽高，256 记成 0。
func dim(v int) uint8 {
	if v >= 256 {
		return 0
	}
	return uint8(v)
}

// groupIcon：RT_GROUP_ICON，和 .ico 的目录一样，只是最后一个字段换成 RT_ICON 的 ID。
func groupIcon(icons []icon) []byte {
	var b bytes.Buffer
	le(&b, uint16(0), uint16(1), uint16(len(icons)))
	for i, ic := range icons {
		le(&b, dim(ic.w), dim(ic.h), uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(ic.data)), uint16(i+1))
	}
	return b.Bytes()
}

// ── 版本信息（VS_VERSIONINFO）──────────────────────────────

type vnode struct {
	key      string
	value    []byte // 文字值是 UTF-16（带结尾 0），二进制值原样
	text     bool
	children []vnode
}

func u16z(s string) []byte {
	var b bytes.Buffer
	for _, c := range utf16.Encode([]rune(s)) {
		le(&b, c)
	}
	le(&b, uint16(0))
	return b.Bytes()
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

// encode：wLength、wValueLength、wType、键名、对齐、值、对齐、子节点。偏移按本节点开头算对齐，
// 节点本身都从 4 字节边界开始，所以和按文件算一样。
func (n vnode) encode() []byte {
	var b bytes.Buffer
	valLen := len(n.value)
	if n.text {
		valLen /= 2 // 文字值按字符数算
	}
	le(&b, uint16(0), uint16(valLen), uint16(b2u(n.text)))
	b.Write(u16z(n.key))
	pad4(&b)
	b.Write(n.value)
	for _, c := range n.children {
		pad4(&b)
		b.Write(c.encode())
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out, uint16(len(out)))
	return out
}

func b2u(v bool) int {
	if v {
		return 1
	}
	return 0
}

func versionInfo(ver string, strs map[string]string) []byte {
	parts := [4]uint16{}
	for i, p := range strings.SplitN(ver, ".", 4) {
		n, _ := strconv.Atoi(p)
		parts[i] = uint16(n)
	}
	ms, ls := uint32(parts[0])<<16|uint32(parts[1]), uint32(parts[2])<<16|uint32(parts[3])
	var fixed bytes.Buffer
	le(&fixed, uint32(0xFEEF04BD), uint32(0x00010000), ms, ls, ms, ls,
		uint32(0x3F), uint32(0), uint32(0x00040004) /* VOS_NT_WINDOWS32 */, uint32(1) /* VFT_APP */, uint32(0), uint32(0), uint32(0))

	var table []vnode
	for _, k := range []string{"CompanyName", "FileDescription", "FileVersion", "LegalCopyright", "OriginalFilename", "ProductName", "ProductVersion"} {
		if v := strs[k]; v != "" {
			table = append(table, vnode{key: k, value: u16z(v), text: true})
		}
	}
	var tr bytes.Buffer
	le(&tr, uint16(langZhCN), uint16(1200))
	root := vnode{key: "VS_VERSION_INFO", value: fixed.Bytes(), children: []vnode{
		{key: "StringFileInfo", text: true, children: []vnode{{key: fmt.Sprintf("%04x04b0", langZhCN), text: true, children: table}}},
		{key: "VarFileInfo", text: true, children: []vnode{{key: "Translation", value: tr.Bytes()}}},
	}}
	return root.encode()
}

// ── COFF 目标文件（.rsrc 节）────────────────────────────────

// coff 把资源排成三层目录（类型 / ID / 语言）+ 数据项 + 数据，放进一个 .rsrc 节。
// 数据项里的 OffsetToData 是映像里的 RVA，链接时才知道：每个都配一条相对节符号的重定位。
func coff(res map[int]map[int][]byte, machine, relType uint16) []byte {
	types := sortedKeys(res)
	// 先算各部分的大小和位置
	dirSize := func(n int) int { return 16 + 8*n }
	off := dirSize(len(types))
	typeDir := map[int]int{}
	for _, t := range types {
		typeDir[t] = off
		off += dirSize(len(res[t]))
	}
	type leaf struct{ t, id, langDir, entry int }
	var leaves []leaf
	for _, t := range types {
		for _, id := range sortedKeys(res[t]) {
			leaves = append(leaves, leaf{t: t, id: id, langDir: off})
			off += dirSize(1)
		}
	}
	for i := range leaves {
		leaves[i].entry = off
		off += 16
	}
	dataOff := make([]int, len(leaves))
	for i, l := range leaves {
		off = (off + 7) &^ 7
		dataOff[i] = off
		off += len(res[l.t][l.id])
	}
	size := (off + 7) &^ 7

	sec := make([]byte, size)
	putDir := func(at, n int) {
		binary.LittleEndian.PutUint16(sec[at+14:], uint16(n)) // NumberOfIdEntries
	}
	putEntry := func(at, id, target int, subdir bool) {
		v := uint32(target)
		if subdir {
			v |= 0x80000000
		}
		binary.LittleEndian.PutUint32(sec[at:], uint32(id))
		binary.LittleEndian.PutUint32(sec[at+4:], v)
	}
	putDir(0, len(types))
	li := 0
	for i, t := range types {
		putEntry(16+8*i, t, typeDir[t], true)
		putDir(typeDir[t], len(res[t]))
		for j := range sortedKeys(res[t]) {
			l := leaves[li]
			putEntry(typeDir[t]+16+8*j, l.id, l.langDir, true)
			putDir(l.langDir, 1)
			lang := 0x0409
			if t == rtVersion {
				lang = langZhCN
			}
			putEntry(l.langDir+16, lang, l.entry, false)
			binary.LittleEndian.PutUint32(sec[l.entry:], uint32(dataOff[li])) // 重定位时加上节的 RVA
			binary.LittleEndian.PutUint32(sec[l.entry+4:], uint32(len(res[t][l.id])))
			copy(sec[dataOff[li]:], res[t][l.id])
			li++
		}
	}

	var b bytes.Buffer
	const hdr, secHdr = 20, 40
	relOff := hdr + secHdr + size
	symOff := relOff + 10*len(leaves)
	// 文件头
	le(&b, machine, uint16(1), uint32(0), uint32(symOff), uint32(1), uint16(0), uint16(0))
	// 节头
	b.WriteString(".rsrc\x00\x00\x00")
	le(&b, uint32(0), uint32(0), uint32(size), uint32(hdr+secHdr), uint32(relOff), uint32(0),
		uint16(len(leaves)), uint16(0), uint32(0x40000040)) // 已初始化数据 | 可读
	b.Write(sec)
	// 重定位：每个数据项的 OffsetToData
	for _, l := range leaves {
		le(&b, uint32(l.entry), uint32(0), relType)
	}
	// 符号表：一个指向 .rsrc 节的静态符号；字符串表为空
	b.WriteString(".rsrc\x00\x00\x00")
	le(&b, uint32(0), int16(1), uint16(0), uint8(3), uint8(0))
	le(&b, uint32(4))
	return b.Bytes()
}

func sortedKeys[V any](m map[int]V) []int {
	ks := make([]int, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	for i := 1; i < len(ks); i++ {
		for j := i; j > 0 && ks[j] < ks[j-1]; j-- {
			ks[j], ks[j-1] = ks[j-1], ks[j]
		}
	}
	return ks
}
