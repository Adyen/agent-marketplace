package cache

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/testutil"
)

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

func TestReadExactGitObjectRejectsExcessDeltaDepth(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	repo := newExactGitRepository(t, "sha1")
	commitHex := strings.TrimSpace(gitTest(t, "", "-C", repo, "rev-parse", "refs/heads/main"))
	commitOID, err := hex.DecodeString(commitHex)
	if err != nil {
		t.Fatal(err)
	}
	reader := &localGitObjectReader{objectsDir: filepath.Join(repo, "objects"), algorithm: "sha1", oidBytesLen: 20}
	defer reader.close()
	if _, _, ok := reader.readObject(commitOID, 0); !ok {
		t.Fatal("top-level commit object was not readable")
	}
	if _, _, ok := reader.readObject(commitOID, 65); ok {
		t.Fatal("object lookup beyond the delta depth bound succeeded")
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
