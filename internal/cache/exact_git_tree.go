package cache

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1" //nolint:gosec // Git sha1 object format verification requires SHA-1.
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// readExactGitTrackedTreeLocal reads and cryptographically verifies the commit
// and tree objects for commitHex directly from gitDir/objects without spawning
// git ls-tree. It only accepts canonical local object stores (no alternates);
// returning ok == false instructs the caller to fall back to git ls-tree.
func readExactGitTrackedTreeLocal(gitDir, algorithm, commitHex, configuredRoot string) (map[string]exactGitTreeEntry, bool) {
	if algorithm != "sha1" && algorithm != "sha256" {
		return nil, false
	}
	oidBytesLen := 20
	if algorithm == "sha256" {
		oidBytesLen = 32
	}
	if len(commitHex) != oidBytesLen*2 {
		return nil, false
	}
	objectsDir := filepath.Join(gitDir, "objects")
	if _, err := os.Lstat(filepath.Join(objectsDir, "info", "alternates")); err == nil {
		return nil, false
	}
	store := &localGitObjectReader{
		objectsDir:  objectsDir,
		algorithm:   algorithm,
		oidBytesLen: oidBytesLen,
	}
	defer store.close()

	commitOID, err := hex.DecodeString(commitHex)
	if err != nil {
		return nil, false
	}
	objType, commitData, ok := store.readObject(commitOID)
	if !ok || objType != "commit" {
		return nil, false
	}
	treeOID, ok := parseGitCommitTreeOID(commitData, oidBytesLen)
	if !ok {
		return nil, false
	}

	prefix := ""
	if configuredRoot != "." {
		parts := strings.Split(configuredRoot, "/")
		currentTree := treeOID
		for _, part := range parts {
			nextOID, isTree, found := store.lookupTreeChild(currentTree, part)
			if !found || !isTree {
				return nil, false
			}
			currentTree = nextOID
		}
		treeOID = currentTree
		prefix = configuredRoot
	}

	expected := make(map[string]exactGitTreeEntry)
	if !store.walkTree(treeOID, prefix, expected, 0) {
		return nil, false
	}
	return expected, true
}

func parseGitCommitTreeOID(data []byte, oidBytesLen int) ([]byte, bool) {
	if !bytes.HasPrefix(data, []byte("tree ")) {
		return nil, false
	}
	rest := data[5:]
	nl := bytes.IndexByte(rest, '\n')
	if nl != oidBytesLen*2 {
		return nil, false
	}
	oid, err := hex.DecodeString(string(rest[:nl]))
	if err != nil || len(oid) != oidBytesLen {
		return nil, false
	}
	return oid, true
}

type localGitPack struct {
	idxData  []byte
	packFile *os.File
	fanout   [256]uint32
	count    uint32
}

type localGitObjectReader struct {
	objectsDir  string
	algorithm   string
	oidBytesLen int
	packsLoaded bool
	packs       []*localGitPack
}

func (r *localGitObjectReader) close() {
	for _, p := range r.packs {
		if p.packFile != nil {
			_ = p.packFile.Close()
		}
	}
	r.packs = nil
}

func (r *localGitObjectReader) verifyOID(objType string, data []byte, want []byte) bool {
	var h hash.Hash
	if r.algorithm == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New() //nolint:gosec // Git sha1 object hash verification.
	}
	var hdr [64]byte
	hdrBuf := append(hdr[:0], objType...)
	hdrBuf = append(hdrBuf, ' ')
	hdrBuf = strconv.AppendInt(hdrBuf, int64(len(data)), 10)
	hdrBuf = append(hdrBuf, 0)
	_, _ = h.Write(hdrBuf)
	_, _ = h.Write(data)
	sum := h.Sum(nil)
	return bytes.Equal(sum, want)
}

func (r *localGitObjectReader) readObject(oid []byte) (string, []byte, bool) {
	if objType, data, ok := r.readLoose(oid); ok {
		return objType, data, true
	}
	if r.algorithm != "sha1" {
		return "", nil, false
	}
	r.loadPacks()
	for _, p := range r.packs {
		offset, found := p.findOffset(oid)
		if !found {
			continue
		}
		objType, data, ok := r.readPackObject(p, offset, 0)
		if !ok {
			return "", nil, false
		}
		if !r.verifyOID(objType, data, oid) {
			return "", nil, false
		}
		return objType, data, true
	}
	return "", nil, false
}

func (r *localGitObjectReader) readLoose(oid []byte) (string, []byte, bool) {
	hexOID := hex.EncodeToString(oid)
	objPath := filepath.Join(r.objectsDir, hexOID[:2], hexOID[2:])
	raw, err := os.ReadFile(objPath)
	if err != nil {
		return "", nil, false
	}
	zr, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", nil, false
	}
	defer func() { _ = zr.Close() }()
	unpacked, err := io.ReadAll(zr)
	if err != nil {
		return "", nil, false
	}
	nul := bytes.IndexByte(unpacked, 0)
	if nul <= 0 {
		return "", nil, false
	}
	header := string(unpacked[:nul])
	objType, sizeStr, ok := strings.Cut(header, " ")
	if !ok {
		return "", nil, false
	}
	size, err := strconv.Atoi(sizeStr)
	if err != nil || size != len(unpacked)-nul-1 {
		return "", nil, false
	}
	content := unpacked[nul+1:]
	if !r.verifyOID(objType, content, oid) {
		return "", nil, false
	}
	return objType, content, true
}

func (r *localGitObjectReader) loadPacks() {
	if r.packsLoaded {
		return
	}
	r.packsLoaded = true
	packDir := filepath.Join(r.objectsDir, "pack")
	entries, err := os.ReadDir(packDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".idx") {
			continue
		}
		idxPath := filepath.Join(packDir, name)
		packPath := filepath.Join(packDir, strings.TrimSuffix(name, ".idx")+".pack")
		idxData, err := os.ReadFile(idxPath)
		if err != nil || len(idxData) < 8+256*4 {
			continue
		}
		// Require pack index v2: magic \xfftOc and version 2.
		if idxData[0] != 0xff || idxData[1] != 't' || idxData[2] != 'O' || idxData[3] != 'c' {
			continue
		}
		if binary.BigEndian.Uint32(idxData[4:8]) != 2 {
			continue
		}
		var fanout [256]uint32
		for i := range 256 {
			fanout[i] = binary.BigEndian.Uint32(idxData[8+i*4 : 12+i*4])
		}
		count := fanout[255]
		minLen := 8 + 256*4 + int(count)*(20+4+4) + 40
		if len(idxData) < minLen {
			continue
		}
		packFile, err := os.Open(packPath)
		if err != nil {
			continue
		}
		r.packs = append(r.packs, &localGitPack{
			idxData:  idxData,
			packFile: packFile,
			fanout:   fanout,
			count:    count,
		})
	}
}

func (p *localGitPack) findOffset(oid []byte) (int64, bool) {
	if len(oid) != 20 || p.count == 0 {
		return 0, false
	}
	var lo uint32
	if oid[0] > 0 {
		lo = p.fanout[oid[0]-1]
	}
	hi := p.fanout[oid[0]]
	oidTable := 8 + 256*4
	for lo < hi {
		mid := lo + (hi-lo)/2
		pos := oidTable + int(mid)*20
		cmp := bytes.Compare(p.idxData[pos:pos+20], oid)
		if cmp == 0 {
			offTable := oidTable + int(p.count)*20 + int(p.count)*4
			offPos := offTable + int(mid)*4
			off32 := binary.BigEndian.Uint32(p.idxData[offPos : offPos+4])
			if off32&0x80000000 == 0 {
				return int64(off32), true
			}
			idx64 := off32 & 0x7fffffff
			off64Table := offTable + int(p.count)*4
			off64Pos := off64Table + int(idx64)*8
			if off64Pos+8 > len(p.idxData) {
				return 0, false
			}
			return int64(binary.BigEndian.Uint64(p.idxData[off64Pos : off64Pos+8])), true
		}
		if cmp < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return 0, false
}

func (r *localGitObjectReader) readPackObject(p *localGitPack, offset int64, depth int) (string, []byte, bool) {
	if depth > 64 || offset < 12 {
		return "", nil, false
	}
	var hdrBuf [64]byte
	n, err := p.packFile.ReadAt(hdrBuf[:], offset)
	if n == 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return "", nil, false
	}
	pos := 0
	b := hdrBuf[pos]
	pos++
	objTypeNum := (b >> 4) & 0x07
	size := uint64(b & 0x0f)
	shift := uint(4)
	for b&0x80 != 0 {
		if pos >= n {
			return "", nil, false
		}
		b = hdrBuf[pos]
		pos++
		size |= uint64(b&0x7f) << shift
		shift += 7
	}
	switch objTypeNum {
	case 1, 2, 3, 4:
		var objType string
		switch objTypeNum {
		case 1:
			objType = "commit"
		case 2:
			objType = "tree"
		case 3:
			objType = "blob"
		case 4:
			objType = "tag"
		}
		data, ok := inflatePackAt(p.packFile, offset+int64(pos), size)
		return objType, data, ok
	case 6: // OBJ_OFS_DELTA
		if pos >= n {
			return "", nil, false
		}
		b = hdrBuf[pos]
		pos++
		negOfs := int64(b & 0x7f)
		for b&0x80 != 0 {
			if pos >= n {
				return "", nil, false
			}
			b = hdrBuf[pos]
			pos++
			negOfs = ((negOfs + 1) << 7) | int64(b&0x7f)
		}
		delta, ok := inflatePackAt(p.packFile, offset+int64(pos), size)
		if !ok {
			return "", nil, false
		}
		baseType, baseData, ok := r.readPackObject(p, offset-negOfs, depth+1)
		if !ok {
			return "", nil, false
		}
		patched, ok := applyGitDelta(baseData, delta)
		return baseType, patched, ok
	case 7: // OBJ_REF_DELTA
		if pos+20 > n {
			return "", nil, false
		}
		baseOID := make([]byte, 20)
		copy(baseOID, hdrBuf[pos:pos+20])
		pos += 20
		delta, ok := inflatePackAt(p.packFile, offset+int64(pos), size)
		if !ok {
			return "", nil, false
		}
		baseType, baseData, ok := r.readObject(baseOID)
		if !ok {
			return "", nil, false
		}
		patched, ok := applyGitDelta(baseData, delta)
		return baseType, patched, ok
	default:
		return "", nil, false
	}
}

func inflatePackAt(f *os.File, offset int64, expectedSize uint64) ([]byte, bool) {
	if expectedSize > 64<<20 {
		return nil, false
	}
	sr := io.NewSectionReader(f, offset, 1<<30)
	zr, err := zlib.NewReader(sr)
	if err != nil {
		return nil, false
	}
	defer func() { _ = zr.Close() }()
	buf := make([]byte, expectedSize)
	if _, err := io.ReadFull(zr, buf); err != nil {
		return nil, false
	}
	return buf, true
}

func applyGitDelta(base, delta []byte) ([]byte, bool) {
	readVarInt := func(pos *int) (uint64, bool) {
		var val uint64
		var shift uint
		for *pos < len(delta) {
			b := delta[*pos]
			*pos++
			val |= uint64(b&0x7f) << shift
			if b&0x80 == 0 {
				return val, true
			}
			shift += 7
		}
		return 0, false
	}
	pos := 0
	srcSize, ok := readVarInt(&pos)
	if !ok || srcSize != uint64(len(base)) {
		return nil, false
	}
	dstSize, ok := readVarInt(&pos)
	if !ok || dstSize > 64<<20 {
		return nil, false
	}
	out := make([]byte, 0, dstSize)
	for pos < len(delta) {
		cmd := delta[pos]
		pos++
		if cmd&0x80 != 0 {
			var cpOff, cpSize uint32
			if cmd&0x01 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpOff |= uint32(delta[pos])
				pos++
			}
			if cmd&0x02 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpOff |= uint32(delta[pos]) << 8
				pos++
			}
			if cmd&0x04 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpOff |= uint32(delta[pos]) << 16
				pos++
			}
			if cmd&0x08 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpOff |= uint32(delta[pos]) << 24
				pos++
			}
			if cmd&0x10 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpSize |= uint32(delta[pos])
				pos++
			}
			if cmd&0x20 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpSize |= uint32(delta[pos]) << 8
				pos++
			}
			if cmd&0x40 != 0 {
				if pos >= len(delta) {
					return nil, false
				}
				cpSize |= uint32(delta[pos]) << 16
				pos++
			}
			if cpSize == 0 {
				cpSize = 0x10000
			}
			if uint64(cpOff)+uint64(cpSize) > uint64(len(base)) {
				return nil, false
			}
			out = append(out, base[cpOff:cpOff+cpSize]...)
		} else if cmd > 0 {
			if pos+int(cmd) > len(delta) {
				return nil, false
			}
			out = append(out, delta[pos:pos+int(cmd)]...)
			pos += int(cmd)
		} else {
			return nil, false
		}
	}
	if uint64(len(out)) != dstSize {
		return nil, false
	}
	return out, true
}

func (r *localGitObjectReader) lookupTreeChild(treeOID []byte, wantName string) ([]byte, bool, bool) {
	objType, data, ok := r.readObject(treeOID)
	if !ok || objType != "tree" {
		return nil, false, false
	}
	pos := 0
	for pos < len(data) {
		sp := bytes.IndexByte(data[pos:], ' ')
		if sp <= 0 {
			return nil, false, false
		}
		mode := string(data[pos : pos+sp])
		pos += sp + 1
		nul := bytes.IndexByte(data[pos:], 0)
		if nul <= 0 {
			return nil, false, false
		}
		name := string(data[pos : pos+nul])
		pos += nul + 1
		if pos+r.oidBytesLen > len(data) {
			return nil, false, false
		}
		childOID := data[pos : pos+r.oidBytesLen]
		pos += r.oidBytesLen
		if name == wantName {
			return childOID, mode == "40000", true
		}
	}
	return nil, false, false
}

func (r *localGitObjectReader) walkTree(treeOID []byte, prefix string, out map[string]exactGitTreeEntry, depth int) bool {
	if depth > 256 {
		return false
	}
	objType, data, ok := r.readObject(treeOID)
	if !ok || objType != "tree" {
		return false
	}
	pos := 0
	for pos < len(data) {
		sp := bytes.IndexByte(data[pos:], ' ')
		if sp <= 0 {
			return false
		}
		mode := string(data[pos : pos+sp])
		pos += sp + 1
		nul := bytes.IndexByte(data[pos:], 0)
		if nul <= 0 {
			return false
		}
		name := string(data[pos : pos+nul])
		pos += nul + 1
		if pos+r.oidBytesLen > len(data) {
			return false
		}
		childOID := data[pos : pos+r.oidBytesLen]
		pos += r.oidBytesLen
		rel := name
		if prefix != "" {
			rel = prefix + "/" + name
		}
		switch mode {
		case "40000":
			if !r.walkTree(childOID, rel, out, depth+1) {
				return false
			}
		case "100644", "100755", "120000":
			out[filepath.FromSlash(rel)] = exactGitTreeEntry{
				mode: mode,
				oid:  hex.EncodeToString(childOID),
			}
		default:
			return false
		}
	}
	return true
}
