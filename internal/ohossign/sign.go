// Package ohossign 为鸿蒙（HarmonyOS / OpenHarmony）PC 的可执行 ELF 写入
// 自签名 .codesign 段。
//
// 鸿蒙内核对 ELF 强制校验代码签名，未签名的可执行文件 execve 会被拒绝
// （终端里表现为 Permission denied / rc=126）。SDK 自带
// binary-sign-tool.jar，但 CI 或没装 DevEco Studio 的机器上拿不到它，
// 因此这里用纯 Go 实现自签（-selfSign 1）所需的最小逻辑：
//
//   - 在文件末尾 4096 字节对齐处追加 4096 字节的 .codesign 段；
//   - 按 fs-verity 规则计算整个文件（.codesign 所在页按全 0 参与）的
//     SHA-256 Merkle 根，写入 256 字节描述符；
//   - 自签名：用「signSize=0 的描述符」的 SHA-256 作为签名块；
//   - 同步更新节头表、节名字表与 ELF 头里的 e_shoff/e_shnum/e_shstrndx。
//
// 只接受 64 位小端 ELF（鸿蒙 PC 的 aarch64 / x86_64 都是）。产物格式与
// SDK 的 `binary-sign-tool sign -selfSign 1` 一致，可用
// `binary-sign-tool display-sign` 校验。
package ohossign

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	elfHeaderSize    = 64
	elfProgramHeader = 56
	elfSectionHeader = 64
	elfClass64       = 2
	elfDataLSB       = 1
	ptLoad           = 1
	shtProgbits      = 1
	shtStrtab        = 3
	shtNobits        = 8
	pageSize         = 4096
	descriptorSize   = 256
	fsVerityBlockLog = 12
	selfSignFlag     = 1 << 4
	codeSignVersion  = 3
	codeSignSection  = ".codesign"
	maxSectionAlign  = 1 << 20
)

type elfHeader struct {
	phoff     uint64
	phentsize uint16
	phnum     uint16
	shoff     uint64
	shentsize uint16
	shnum     uint16
	shstrndx  uint16
}

type elfSegment struct {
	typ    uint32
	offset uint64
	filesz uint64
}

type elfSection struct {
	name       string
	nameOffset uint32
	typ        uint32
	flags      uint64
	addr       uint64
	offset     uint64
	size       uint64
	link       uint32
	info       uint32
	addralign  uint64
	entsize    uint64
}

type elfImage struct {
	header   elfHeader
	segments []elfSegment
	sections []elfSection
	data     []byte
}

type signedImage struct {
	data       []byte
	codeOffset int
}

// SignFile 读取 inputPath 的 ELF，写入自签名 .codesign 段后原子地写到
// outputPath（inputPath 与 outputPath 可以相同）。
func SignFile(inputPath, outputPath string) error {
	if inputPath == "" || outputPath == "" {
		return errors.New("input and output paths are required")
	}
	info, err := os.Stat(inputPath)
	if err != nil {
		return fmt.Errorf("stat input: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("input is not a regular file")
	}
	data, err := os.ReadFile(inputPath)
	if err != nil {
		return fmt.Errorf("read input: %w", err)
	}
	image, err := parseELF64(data)
	if err != nil {
		return fmt.Errorf("parse ELF: %w", err)
	}
	out, err := rewriteELF(image)
	if err != nil {
		return fmt.Errorf("rewrite ELF: %w", err)
	}
	block := codeSignBlock(len(out.data), merkleRoot(out.data, out.codeOffset))
	copy(out.data[out.codeOffset:], block)
	if err := atomicWrite(outputPath, out.data, info.Mode().Perm()); err != nil {
		return err
	}
	return nil
}

func parseELF64(data []byte) (*elfImage, error) {
	if len(data) < elfHeaderSize || string(data[:4]) != "\x7fELF" {
		return nil, errors.New("input is not an ELF file")
	}
	if data[4] != elfClass64 {
		return nil, fmt.Errorf("unsupported ELF class %d (only ELF64 is supported)", data[4])
	}
	if data[5] != elfDataLSB || data[6] != 1 {
		return nil, errors.New("unsupported ELF byte order or version")
	}
	order := binary.LittleEndian
	h := elfHeader{
		phoff:     order.Uint64(data[32:40]),
		shoff:     order.Uint64(data[40:48]),
		phentsize: order.Uint16(data[54:56]),
		phnum:     order.Uint16(data[56:58]),
		shentsize: order.Uint16(data[58:60]),
		shnum:     order.Uint16(data[60:62]),
		shstrndx:  order.Uint16(data[62:64]),
	}
	if h.phnum > 0 {
		if h.phentsize != elfProgramHeader || !inRange(h.phoff, uint64(h.phentsize)*uint64(h.phnum), len(data)) {
			return nil, errors.New("invalid ELF program header table")
		}
	}
	segments := make([]elfSegment, h.phnum)
	for i := range segments {
		off := h.phoff + uint64(i)*uint64(h.phentsize)
		p := data[off:]
		segments[i] = elfSegment{
			typ:    order.Uint32(p[0:4]),
			offset: order.Uint64(p[8:16]),
			filesz: order.Uint64(p[32:40]),
		}
		if !inRange(segments[i].offset, segments[i].filesz, len(data)) {
			return nil, errors.New("invalid ELF program segment extent")
		}
	}
	if h.shnum == 0 {
		return nil, errors.New("ELF has no section header table")
	}
	if h.shentsize != elfSectionHeader || !inRange(h.shoff, uint64(h.shentsize)*uint64(h.shnum), len(data)) {
		return nil, errors.New("invalid ELF section header table")
	}
	if h.shstrndx >= h.shnum {
		return nil, errors.New("invalid ELF section name table index")
	}
	sections := make([]elfSection, h.shnum)
	for i := range sections {
		off := h.shoff + uint64(i)*uint64(h.shentsize)
		p := data[off:]
		sections[i] = elfSection{
			nameOffset: order.Uint32(p[0:4]),
			typ:        order.Uint32(p[4:8]),
			flags:      order.Uint64(p[8:16]),
			addr:       order.Uint64(p[16:24]),
			offset:     order.Uint64(p[24:32]),
			size:       order.Uint64(p[32:40]),
			link:       order.Uint32(p[40:44]),
			info:       order.Uint32(p[44:48]),
			addralign:  order.Uint64(p[48:56]),
			entsize:    order.Uint64(p[56:64]),
		}
	}
	nameTable := sections[h.shstrndx]
	if nameTable.typ != shtStrtab || !inRange(nameTable.offset, nameTable.size, len(data)) {
		return nil, errors.New("invalid ELF section name table")
	}
	names := data[nameTable.offset : nameTable.offset+nameTable.size]
	for i := range sections {
		name, err := readCString(names, sections[i].nameOffset)
		if err != nil {
			return nil, fmt.Errorf("section %d name: %w", i, err)
		}
		sections[i].name = name
		if sections[i].typ != shtNobits && !inRange(sections[i].offset, sections[i].size, len(data)) {
			return nil, fmt.Errorf("section %q data is outside the file", name)
		}
	}
	return &elfImage{header: h, segments: segments, sections: sections, data: data}, nil
}

func readCString(table []byte, offset uint32) (string, error) {
	if uint64(offset) >= uint64(len(table)) {
		return "", errors.New("name offset is outside the string table")
	}
	end := offset
	for end < uint32(len(table)) && table[end] != 0 {
		end++
	}
	if end == uint32(len(table)) {
		return "", errors.New("unterminated section name")
	}
	return string(table[offset:end]), nil
}

func rewriteELF(image *elfImage) (signedImage, error) {
	// 已经签过名的文件从旧 .codesign 处截断再重签，保证结果幂等。
	cut := uint64(len(image.data))
	for _, s := range image.sections[1:] {
		if s.name == codeSignSection && s.typ != shtNobits && s.offset < cut {
			cut = s.offset
		}
	}
	if cut < elfHeaderSize {
		return signedImage{}, errors.New("existing .codesign section overlaps the ELF header")
	}
	for _, seg := range image.segments {
		if seg.typ == ptLoad && seg.offset+seg.filesz > cut {
			return signedImage{}, errors.New("loadable segment extends beyond the retired .codesign section")
		}
	}
	base := append([]byte(nil), image.data[:cut]...)

	// 旧的节头表 / 节名字表要么被搬走，要么不能留在原位留下过期数据。
	tableSize := uint64(image.header.shentsize) * uint64(image.header.shnum)
	if inRange(image.header.shoff, tableSize, len(base)) {
		clearBytes(base[image.header.shoff : image.header.shoff+tableSize])
	}
	for i, s := range image.sections {
		if i == 0 {
			continue
		}
		if i == int(image.header.shstrndx) || isSignatureSection(s.name) {
			if s.typ != shtNobits && inRange(s.offset, s.size, len(base)) {
				clearBytes(base[s.offset : s.offset+s.size])
			}
		}
	}

	kept := make([]elfSection, 0, len(image.sections)+1)
	kept = append(kept, image.sections[0])
	for i := 1; i < len(image.sections); i++ {
		s := image.sections[i]
		if i == int(image.header.shstrndx) || isSignatureSection(s.name) {
			continue
		}
		if s.typ != shtNobits && s.offset+s.size > cut {
			// 旧签名之后还残留数据节：挪到截断点之前，避免重签时丢失。
			if s.addralign != 0 && (s.addralign&(s.addralign-1) != 0 || s.addralign > maxSectionAlign) {
				return signedImage{}, fmt.Errorf("section %s declares unsupported alignment %d", s.name, s.addralign)
			}
			align := s.addralign
			if align == 0 {
				align = 1
			}
			src := image.data[s.offset : s.offset+s.size]
			s.offset = alignUp(uint64(len(base)), align)
			base = append(base, make([]byte, int(s.offset)-len(base))...)
			base = append(base, src...)
		}
		kept = append(kept, s)
	}

	codeOffset := alignUp(uint64(len(base)), pageSize)
	shstrIndex := len(kept)
	kept = append(kept,
		elfSection{name: ".shstrtab", typ: shtStrtab, addralign: 1},
		elfSection{name: codeSignSection, typ: shtProgbits, offset: codeOffset, size: pageSize, addralign: pageSize},
	)
	stringTable, nameOffsets := makeStringTable(kept)
	for i := range kept {
		kept[i].nameOffset = nameOffsets[i]
	}
	sectionHeaderOffset := alignUp(codeOffset+pageSize, 8)
	shstrOffset := sectionHeaderOffset + elfSectionHeader*uint64(len(kept))
	kept[shstrIndex].offset = shstrOffset
	kept[shstrIndex].size = uint64(len(stringTable))
	newSize := shstrOffset + uint64(len(stringTable))
	if newSize > uint64(^uint(0)>>1) {
		return signedImage{}, errors.New("signed ELF is too large")
	}
	output := make([]byte, int(newSize))
	copy(output, base)
	copy(output[shstrOffset:], stringTable)
	writeSectionHeaders(output[sectionHeaderOffset:], kept)
	writeELFHeader(output, sectionHeaderOffset, uint16(len(kept)), uint16(shstrIndex))
	return signedImage{data: output, codeOffset: int(codeOffset)}, nil
}

func makeStringTable(sections []elfSection) ([]byte, []uint32) {
	table := []byte{0}
	offsets := make([]uint32, len(sections))
	for i := 1; i < len(sections); i++ {
		offsets[i] = uint32(len(table))
		table = append(table, sections[i].name...)
		table = append(table, 0)
	}
	return table, offsets
}

func writeELFHeader(data []byte, shoff uint64, shnum, shstrndx uint16) {
	binary.LittleEndian.PutUint64(data[40:48], shoff)
	binary.LittleEndian.PutUint16(data[60:62], shnum)
	binary.LittleEndian.PutUint16(data[62:64], shstrndx)
}

func writeSectionHeaders(data []byte, sections []elfSection) {
	for i, s := range sections {
		out := data[i*elfSectionHeader : (i+1)*elfSectionHeader]
		binary.LittleEndian.PutUint32(out[0:4], s.nameOffset)
		binary.LittleEndian.PutUint32(out[4:8], s.typ)
		binary.LittleEndian.PutUint64(out[8:16], s.flags)
		binary.LittleEndian.PutUint64(out[16:24], s.addr)
		binary.LittleEndian.PutUint64(out[24:32], s.offset)
		binary.LittleEndian.PutUint64(out[32:40], s.size)
		binary.LittleEndian.PutUint32(out[40:44], s.link)
		binary.LittleEndian.PutUint32(out[44:48], s.info)
		binary.LittleEndian.PutUint64(out[48:56], s.addralign)
		binary.LittleEndian.PutUint64(out[56:64], s.entsize)
	}
}

// merkleRoot 按 fs-verity 的布局计算 SHA-256 Merkle 根。
// codeOffset 所在页是 .codesign 段本身，计算时按全 0 处理（签名不覆盖自身）。
func merkleRoot(data []byte, codeOffset int) []byte {
	leafCount := (len(data) + pageSize - 1) / pageSize
	if leafCount == 0 {
		return nil
	}
	codePage := codeOffset / pageSize
	leaves := make([]byte, leafCount*sha256.Size)
	for i := 0; i < leafCount; i++ {
		if i == codePage {
			continue // 留 32 字节 0
		}
		var page [pageSize]byte
		start := i * pageSize
		end := start + pageSize
		if end > len(data) {
			end = len(data)
		}
		copy(page[:], data[start:end])
		digest := sha256.Sum256(page[:])
		copy(leaves[i*sha256.Size:], digest[:])
	}
	if len(data) <= pageSize {
		return append([]byte(nil), leaves[:sha256.Size]...)
	}
	level := leaves
	for {
		if len(level) <= pageSize {
			var rootPage [pageSize]byte
			copy(rootPage[:], level)
			root := sha256.Sum256(rootPage[:])
			return root[:]
		}
		pageCount := (len(level) + pageSize - 1) / pageSize
		next := make([]byte, pageCount*sha256.Size)
		for i := 0; i < pageCount; i++ {
			var page [pageSize]byte
			start := i * pageSize
			end := start + pageSize
			if end > len(level) {
				end = len(level)
			}
			copy(page[:], level[start:end])
			digest := sha256.Sum256(page[:])
			copy(next[i*sha256.Size:], digest[:])
		}
		level = next
	}
}

func descriptor(fileSize int, root []byte, signSize uint32) []byte {
	result := make([]byte, descriptorSize)
	result[0] = 1                // 描述符版本
	result[1] = 1                // SHA-256
	result[2] = fsVerityBlockLog // 页大小 log2
	binary.LittleEndian.PutUint32(result[4:8], signSize)
	binary.LittleEndian.PutUint64(result[8:16], uint64(fileSize))
	copy(result[16:16+sha256.Size], root)
	binary.LittleEndian.PutUint32(result[112:116], selfSignFlag)
	result[255] = codeSignVersion
	return result
}

func codeSignBlock(fileSize int, root []byte) []byte {
	unsigned := descriptor(fileSize, root, 0)
	signature := sha256.Sum256(unsigned)
	signed := descriptor(fileSize, root, sha256.Size)
	block := make([]byte, pageSize)
	binary.LittleEndian.PutUint32(block[0:4], 1)
	binary.LittleEndian.PutUint32(block[4:8], descriptorSize+sha256.Size)
	copy(block[8:8+descriptorSize], signed)
	copy(block[8+descriptorSize:], signature[:])
	return block
}

func isSignatureSection(name string) bool {
	return name == codeSignSection || name == ".profile" || name == ".permission"
}

func inRange(offset, size uint64, total int) bool {
	if offset > uint64(total) {
		return false
	}
	return size <= uint64(total)-offset
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func alignUp(v, align uint64) uint64 {
	return (v + align - 1) &^ (align - 1)
}

func atomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".ohossign-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write signed file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod signed file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close signed file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	tmpName = ""
	return nil
}
