package cache

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/testutil"
)

func TestExactGitRootedPackScanChargesRejectedIndexes(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	repo := newExactGitRepository(t, "sha1")
	gitTest(t, repo, "repack", "-ad")
	indexes, err := filepath.Glob(filepath.Join(repo, "objects", "pack", "*.idx"))
	if err != nil || len(indexes) != 1 {
		t.Fatalf("fixture pack indexes = %v, %v; want one", indexes, err)
	}
	index, err := os.ReadFile(indexes[0])
	if err != nil {
		t.Fatal(err)
	}
	rootPath := t.TempDir()
	objects := filepath.Join(rootPath, "objects")
	packDir := filepath.Join(objects, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.idx", "b.idx"} {
		if err := os.WriteFile(filepath.Join(packDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.Open(packDir)
	if err != nil {
		t.Fatal(err)
	}
	slots, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil || len(slots) != 2 {
		t.Fatalf("fixture index slots = %v, %v; want two", slots, err)
	}
	if err := os.Truncate(filepath.Join(packDir, slots[0].Name()), maxLocalGitObjectBytes-1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, slots[1].Name()), index, 0o600); err != nil {
		t.Fatal(err)
	}
	packPath := strings.TrimSuffix(indexes[0], ".idx") + ".pack"
	if err := os.Rename(packPath, filepath.Join(packDir, strings.TrimSuffix(slots[1].Name(), ".idx")+".pack")); err != nil {
		t.Fatal(err)
	}
	oid, err := hex.DecodeString(strings.TrimSpace(gitTest(t, repo, "rev-parse", "refs/heads/main")))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	unrooted := &localGitObjectReader{objectsDir: objects, algorithm: "sha1", oidBytesLen: len(oid)}
	defer unrooted.close()
	if kind, _, ok := unrooted.readObject(oid, 0); !ok || kind != "commit" {
		t.Fatalf("unrooted reader missed the valid packed commit: kind = %q, ok = %v", kind, ok)
	}
	rooted := &localGitObjectReader{root: root, objectsDir: "objects", algorithm: "sha1", oidBytesLen: len(oid)}
	defer rooted.close()
	if _, _, ok := rooted.readObject(oid, 0); ok {
		t.Fatal("rooted reader found the valid packed commit after the rejected index spent the byte budget")
	}
}

func TestPackFanoutRejectsNonMonotoneTable(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fanoutEdit func([]byte)
		wantPacks  int
	}{
		{name: "non-monotone", fanoutEdit: func(idx []byte) {
			binary.BigEndian.PutUint32(idx[8:12], 2)
			binary.BigEndian.PutUint32(idx[12:16], 1)
		}},
		{name: "count exceeds index", fanoutEdit: func(idx []byte) {
			binary.BigEndian.PutUint32(idx[8+255*4:12+255*4], ^uint32(0))
		}},
		{name: "monotone empty pack", wantPacks: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := filepath.Join(t.TempDir(), "objects")
			packDir := filepath.Join(objects, "pack")
			if err := os.MkdirAll(packDir, 0o755); err != nil {
				t.Fatal(err)
			}
			pack, idx := emptyPackIndexFixture()
			if tc.fanoutEdit != nil {
				tc.fanoutEdit(idx)
			}
			if err := os.WriteFile(filepath.Join(packDir, "pack-test.pack"), pack, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(packDir, "pack-test.idx"), idx, 0o600); err != nil {
				t.Fatal(err)
			}
			reader := &localGitObjectReader{objectsDir: objects, algorithm: "sha1", oidBytesLen: 20}
			defer reader.close()
			reader.loadPacks()
			if got := len(reader.packs); got != tc.wantPacks {
				t.Fatalf("registered packs = %d, want %d", got, tc.wantPacks)
			}
		})
	}
}

func emptyPackIndexFixture() ([]byte, []byte) {
	pack := []byte{'P', 'A', 'C', 'K', 0, 0, 0, 2, 0, 0, 0, 0}
	packSum := sha1.Sum(pack)
	pack = append(pack, packSum[:]...)

	idx := make([]byte, 8+256*4)
	idx[0], idx[1], idx[2], idx[3] = 0xff, 't', 'O', 'c'
	binary.BigEndian.PutUint32(idx[4:8], 2)
	idx = append(idx, packSum[:]...)
	idxSum := sha1.Sum(idx)
	idx = append(idx, idxSum[:]...)
	return pack, idx
}

func TestPackFanoutOffsetLookupRejectsOutOfBoundsWideIndex(t *testing.T) {
	pack := &localGitPack{
		idxData: make([]byte, 8+256*4),
		count:   1 << 31,
	}
	pack.fanout[0] = pack.count
	if _, ok := pack.findOffset(make([]byte, 20)); ok {
		t.Fatal("out-of-bounds wide index returned an object offset")
	}
}

func TestReadExactGitObjectAcceptsIndexedRefDeltaAtDepthBound(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	repo := filepath.Join(t.TempDir(), "repo")
	gitTest(t, "", "init", repo)
	baseContent := []byte(strings.Repeat("function render(value) {\n  return value + ' stable repeated text';\n}\n", 80))
	deltaContent := []byte(strings.Replace(string(baseContent), "stable repeated text", "updated repeated text", 1))
	for name, content := range map[string][]byte{"base.txt": baseContent, "delta.txt": deltaContent} {
		if err := os.WriteFile(filepath.Join(repo, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	baseOID := strings.TrimSpace(gitTest(t, repo, "hash-object", "-w", "base.txt"))
	deltaOID := strings.TrimSpace(gitTest(t, repo, "hash-object", "-w", "delta.txt"))
	objectsDir := filepath.Join(t.TempDir(), "objects")
	packDir := filepath.Join(objectsDir, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packPrefix := filepath.Join(packDir, "pack")
	packObjects := exec.Command("git", "-C", repo, "pack-objects", "--window=10", "--depth=1", "--no-delta-base-offset", packPrefix)
	packObjects.Stdin = strings.NewReader(baseOID + "\n" + deltaOID + "\n")
	packObjects.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	packOutput, err := packObjects.CombinedOutput()
	if err != nil {
		t.Fatalf("git pack-objects: %v\n%s", err, packOutput)
	}
	packPath := packPrefix + "-" + strings.TrimSpace(string(packOutput)) + ".pack"
	gitTest(t, "", "index-pack", "--index-version=2", packPath)
	verifyOutput := gitTest(t, "", "verify-pack", "-v", strings.TrimSuffix(packPath, ".pack")+".idx")
	knownContents := map[string]string{baseOID: string(baseContent), deltaOID: string(deltaContent)}
	var refDeltaOID []byte
	var wantContent string
	for _, line := range strings.Split(verifyOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 || fields[1] != "blob" {
			continue
		}
		depth, err := strconv.Atoi(fields[5])
		if err != nil || depth == 0 {
			continue
		}
		content, ok := knownContents[fields[0]]
		if !ok {
			t.Fatalf("verify-pack reported unexpected deltified blob %s", fields[0])
		}
		refDeltaOID, err = hex.DecodeString(fields[0])
		if err != nil {
			t.Fatal(err)
		}
		wantContent = content
		break
	}
	if refDeltaOID == nil {
		t.Fatalf("verify-pack reported no deltified blob:\n%s", verifyOutput)
	}
	reader := &localGitObjectReader{objectsDir: objectsDir, algorithm: "sha1", oidBytesLen: 20}
	defer reader.close()
	objType, data, ok := reader.readObject(refDeltaOID, 63)
	if !ok || objType != "blob" || string(data) != wantContent {
		t.Fatalf("readObject at depth 63 = %q, %q, %t; want blob %q", objType, data, ok, wantContent)
	}
	if _, _, ok := reader.readObject(refDeltaOID, 64); ok {
		t.Fatal("REF_DELTA lookup at depth 64 succeeded")
	}
}

func TestReadLooseObjectBounds(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	for _, tc := range []struct {
		name             string
		content          []byte
		compressedLarger bool
	}{
		{name: "compressed", content: []byte("x"), compressedLarger: true},
		{name: "inflated", content: []byte(strings.Repeat("x", 128))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := filepath.Join(t.TempDir(), "repo")
			gitTest(t, "", "init", repo)
			if err := os.WriteFile(filepath.Join(repo, "blob.txt"), tc.content, 0o644); err != nil {
				t.Fatal(err)
			}
			oidHex := strings.TrimSpace(gitTest(t, repo, "hash-object", "-w", "blob.txt"))
			oid, err := hex.DecodeString(oidHex)
			if err != nil {
				t.Fatal(err)
			}
			objectsDir := filepath.Join(repo, ".git", "objects")
			raw, err := os.ReadFile(filepath.Join(objectsDir, oidHex[:2], oidHex[2:]))
			if err != nil {
				t.Fatal(err)
			}
			unpackedSize := len("blob "+strconv.Itoa(len(tc.content))+"\x00") + len(tc.content)
			if tc.compressedLarger && len(raw) <= unpackedSize {
				t.Fatalf("compressed size %d, inflated size %d; want compressed size larger", len(raw), unpackedSize)
			}
			if !tc.compressedLarger && unpackedSize <= len(raw) {
				t.Fatalf("inflated size %d, compressed size %d; want inflated size larger", unpackedSize, len(raw))
			}
			limit := int64(max(len(raw), unpackedSize))
			reader := &localGitObjectReader{objectsDir: objectsDir, algorithm: "sha1", oidBytesLen: 20}
			objType, data, ok := reader.readLoose(oid, limit)
			if !ok || objType != "blob" || string(data) != string(tc.content) {
				t.Fatalf("readLoose at exact limit = %q, %q, %t; want blob %q", objType, data, ok, tc.content)
			}
			if _, _, ok := reader.readLoose(oid, limit-1); ok {
				t.Fatalf("readLoose at limit %d succeeded; want a miss", limit-1)
			}
		})
	}
}

func TestApplyGitDeltaBoundsReconstructedOutput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delta []byte
		want  string
		ok    bool
	}{
		{name: "copy exceeds destination", delta: []byte{3, 1, 0x90, 3}},
		{name: "literal exceeds destination", delta: []byte{3, 1, 3, 'a', 'b', 'c'}},
		{name: "valid literal and copy", delta: []byte{3, 4, 1, 'x', 0x90, 3}, want: "xabc", ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := applyGitDelta([]byte("abc"), tc.delta)
			if ok != tc.ok || string(got) != tc.want {
				t.Fatalf("applyGitDelta = %q, %t; want %q, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestApplyGitDeltaZeroDestinationDoesNotAllocate(t *testing.T) {
	base := []byte("abc")
	for _, tc := range []struct {
		name  string
		delta []byte
	}{
		{name: "copy", delta: []byte{3, 0, 0x90, 3}},
		{name: "literal", delta: []byte{3, 0, 3, 'a', 'b', 'c'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := applyGitDelta(base, tc.delta); ok || got != nil {
				t.Fatalf("zero-destination delta = %q, %t; want nil, false", got, ok)
			}
			if got := testing.AllocsPerRun(10, func() {
				_, _ = applyGitDelta(base, tc.delta)
			}); got != 0 {
				t.Fatalf("zero-destination delta allocated %g times per run, want 0", got)
			}
		})
	}
}
