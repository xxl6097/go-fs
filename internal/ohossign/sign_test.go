package ohossign

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// fixtureELF 构造一个尽量贴近 Go 产物布局的最小 ELF64 可执行文件：
// ELF 头 + 一个 PT_LOAD 程序头 + 节头表 + .text + 文件末尾的 .shstrtab。
func fixtureELF() []byte {
	const (
		phOff    = 0x40
		shOff    = 0x80
		textOff  = 0x200
		textSize = 0x40
		shstrOff = 0x300
	)
	names := []byte("\x00.text\x00.shstrtab\x00")
	data := make([]byte, shstrOff+len(names))
	order := binary.LittleEndian

	copy(data[0:4], "\x7fELF")
	data[4] = elfClass64
	data[5] = elfDataLSB
	data[6] = 1
	order.PutUint16(data[16:18], 2)   // ET_EXEC
	order.PutUint16(data[18:20], 183) // EM_AARCH64
	order.PutUint32(data[20:24], 1)   // EV_CURRENT
	order.PutUint64(data[24:32], 0x400000)
	order.PutUint64(data[32:40], phOff)
	order.PutUint64(data[40:48], shOff)
	order.PutUint16(data[52:54], elfHeaderSize)
	order.PutUint16(data[54:56], elfProgramHeader)
	order.PutUint16(data[56:58], 1)
	order.PutUint16(data[58:60], elfSectionHeader)
	order.PutUint16(data[60:62], 3)
	order.PutUint16(data[62:64], 2) // shstrndx

	p := data[phOff : phOff+elfProgramHeader]
	order.PutUint32(p[0:4], ptLoad)
	order.PutUint32(p[4:8], 5) // R+X
	order.PutUint64(p[8:16], 0)
	order.PutUint64(p[16:24], 0x400000)
	order.PutUint64(p[24:32], 0x400000)
	order.PutUint64(p[32:40], uint64(len(data)))
	order.PutUint64(p[40:48], uint64(len(data)))
	order.PutUint64(p[48:56], 0x1000)

	s1 := data[shOff+elfSectionHeader : shOff+2*elfSectionHeader]
	order.PutUint32(s1[0:4], 1) // ".text"
	order.PutUint32(s1[4:8], shtProgbits)
	order.PutUint64(s1[8:16], 6) // ALLOC|EXECINSTR
	order.PutUint64(s1[16:24], 0x400000+textOff)
	order.PutUint64(s1[24:32], textOff)
	order.PutUint64(s1[32:40], textSize)
	order.PutUint64(s1[48:56], 16)

	s2 := data[shOff+2*elfSectionHeader : shOff+3*elfSectionHeader]
	order.PutUint32(s2[0:4], 7) // ".shstrtab"
	order.PutUint32(s2[4:8], shtStrtab)
	order.PutUint64(s2[24:32], shstrOff)
	order.PutUint64(s2[32:40], uint64(len(names)))
	order.PutUint64(s2[48:56], 1)

	for i := 0; i < textSize; i++ {
		data[textOff+i] = 0xAA
	}
	copy(data[shstrOff:], names)
	return data
}

func TestSignFileAddsValidCodesignSection(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "app")
	outPath := filepath.Join(dir, "app.signed")
	if err := os.WriteFile(inPath, fixtureELF(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SignFile(inPath, outPath); err != nil {
		t.Fatalf("SignFile: %v", err)
	}
	signed, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", info.Mode().Perm())
	}

	img, err := parseELF64(signed)
	if err != nil {
		t.Fatalf("parse signed ELF: %v", err)
	}
	var code *elfSection
	byName := map[string]elfSection{}
	for i := range img.sections {
		byName[img.sections[i].name] = img.sections[i]
	}
	if s, ok := byName[codeSignSection]; !ok {
		t.Fatal("missing .codesign section")
	} else {
		code = &s
	}
	if code.offset%pageSize != 0 || code.size != pageSize || code.addralign != pageSize {
		t.Errorf(".codesign geometry offset=%#x size=%#x align=%#x", code.offset, code.size, code.addralign)
	}
	if img.header.shnum != 4 || img.header.shstrndx != 2 {
		t.Errorf("header shnum=%d shstrndx=%d, want 4/2", img.header.shnum, img.header.shstrndx)
	}
	if img.header.shoff != alignUp(code.offset+code.size, 8) {
		t.Errorf("e_shoff = %#x, want %#x", img.header.shoff, alignUp(code.offset+code.size, 8))
	}
	text := byName[".text"]
	if text.offset != 0x200 || text.size != 0x40 {
		t.Errorf(".text changed: offset=%#x size=%#x", text.offset, text.size)
	}
	if !bytes.Equal(signed[text.offset:text.offset+text.size], bytes.Repeat([]byte{0xAA}, 0x40)) {
		t.Error(".text contents changed")
	}
	for _, seg := range img.segments {
		if seg.typ == ptLoad && seg.offset+seg.filesz > code.offset {
			t.Errorf("PT_LOAD overlaps .codesign: end=%#x code=%#x", seg.offset+seg.filesz, code.offset)
		}
	}

	block := signed[code.offset : code.offset+code.size]
	if got := binary.LittleEndian.Uint32(block[0:4]); got != 1 {
		t.Errorf("block type = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint32(block[4:8]); got != descriptorSize+sha256.Size {
		t.Errorf("block size = %d, want %d", got, descriptorSize+sha256.Size)
	}
	desc := block[8 : 8+descriptorSize]
	if desc[0] != 1 || desc[1] != 1 || desc[2] != fsVerityBlockLog {
		t.Errorf("descriptor head = % x", desc[:3])
	}
	if got := binary.LittleEndian.Uint32(desc[4:8]); got != sha256.Size {
		t.Errorf("signSize = %d, want %d", got, sha256.Size)
	}
	if got := binary.LittleEndian.Uint64(desc[8:16]); got != uint64(len(signed)) {
		t.Errorf("fileSize = %d, want %d", got, len(signed))
	}
	if got := binary.LittleEndian.Uint32(desc[112:116]); got != selfSignFlag {
		t.Errorf("flags = %#x, want %#x", got, selfSignFlag)
	}
	if desc[255] != codeSignVersion {
		t.Errorf("code sign version = %d, want %d", desc[255], codeSignVersion)
	}
	wantRoot := merkleRoot(signed, int(code.offset))
	if !bytes.Equal(desc[16:48], wantRoot) {
		t.Errorf("root = %x, want %x", desc[16:48], wantRoot)
	}
	unsigned := descriptor(len(signed), wantRoot, 0)
	wantSig := sha256.Sum256(unsigned)
	if !bytes.Equal(block[8+descriptorSize:8+descriptorSize+sha256.Size], wantSig[:]) {
		t.Errorf("signature mismatch")
	}
}

func TestSignFileIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app")
	if err := os.WriteFile(path, fixtureELF(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SignFile(path, path); err != nil {
		t.Fatalf("first SignFile: %v", err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := SignFile(path, path); err != nil {
		t.Fatalf("second SignFile: %v", err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("re-signing changed output: len %d -> %d", len(first), len(second))
	}
}

func TestSignFileRejectsNonELF(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "not-elf")
	outPath := filepath.Join(dir, "out")
	if err := os.WriteFile(inPath, []byte("not an elf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SignFile(inPath, outPath); err == nil {
		t.Fatal("SignFile succeeded on non-ELF input")
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Errorf("output should not be created on failure, stat err = %v", err)
	}
}
