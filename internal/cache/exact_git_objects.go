package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	gitformat "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/object"
)

func initExactGitObjectStore(ctx context.Context, store, algorithm string) error {
	stage, err := os.MkdirTemp(filepath.Dir(store), ".objects-stage-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	format, version, extension := gitformat.SHA1, "0", ""
	if algorithm == "sha256" {
		format, version, extension = gitformat.SHA256, "1", "[extensions]\n\tobjectformat = sha256\n"
	}
	repo, err := git.PlainInit(stage, true, git.WithObjectFormat(format))
	if err != nil {
		return err
	}
	if err := repo.Close(); err != nil {
		return err
	}
	config := filepath.Join(stage, "config")
	if err := os.Chmod(config, 0o600); err != nil {
		return err
	}
	data := "[core]\n\trepositoryformatversion = " + version + "\n\tfilemode = true\n\tbare = true\n" + extension
	if err := os.WriteFile(config, []byte(data), 0o600); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publishRenamedDirectory(stage, store, syncExactGitDirectory)
}

type verifiedGitObject struct {
	hash plumbing.Hash
	kind plumbing.ObjectType
	data []byte
}

func (o verifiedGitObject) Hash() plumbing.Hash       { return o.hash }
func (o verifiedGitObject) Type() plumbing.ObjectType { return o.kind }
func (o verifiedGitObject) Size() int64               { return int64(len(o.data)) }
func (o verifiedGitObject) Reader() (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(o.data)), nil
}
func (o verifiedGitObject) Writer() (io.WriteCloser, error) { return nil, errors.ErrUnsupported }
func (verifiedGitObject) SetType(plumbing.ObjectType)       {}
func (verifiedGitObject) SetSize(int64)                     {}

func decodeExactGitObject(r *localGitObjectReader, hash plumbing.Hash, kind plumbing.ObjectType, decode func(plumbing.EncodedObject) error) bool {
	if hash.Size() != r.oidBytesLen || hash.IsZero() {
		return false
	}
	typ, data, ok := r.readObject(hash.Bytes(), 0)
	return ok && typ == kind.String() && decode(verifiedGitObject{hash, kind, data}) == nil
}

func inspectExactGitLocalObject(ctx context.Context, state exactGitLocalState, oid GitOID, root string) bool {
	if state.objectFormat != oid.Algorithm() {
		return false
	}
	dir, err := os.OpenRoot(state.gitDir)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	for _, name := range []string{".git", "commondir", "refs/replace"} {
		if _, err := dir.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	for _, name := range []string{"objects", "objects/info", "refs"} {
		if info, err := dir.Lstat(name); err != nil || !info.IsDir() {
			return false
		}
	}
	if !errors.Is(statExactGitAlternates(dir.Lstat, "objects"), os.ErrNotExist) {
		return false
	}
	boundary, err := fsboundary.RootDirectory(dir)
	if err != nil {
		return false
	}
	defer func() { _ = boundary.Close() }()
	packed, _, err := boundary.ReadFile("packed-refs", maxLocalGitObjectBytes)
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || bytes.Contains(packed, []byte(" refs/replace/")) {
		return false
	}
	head, _, err := boundary.ReadFile("HEAD", 1024)
	ref, symbolic := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: ")
	if err != nil || !symbolic || !strings.HasPrefix(ref, "refs/") || plumbing.ReferenceName(ref).Validate() != nil {
		return false
	}
	hash := plumbing.NewHash(oid.Hex())
	reader := localGitObjectReader{root: dir, objectsDir: "objects", algorithm: oid.Algorithm(), oidBytesLen: hash.Size()}
	defer reader.close()
	var commit object.Commit
	if !decodeExactGitObject(&reader, hash, plumbing.CommitObject, commit.Decode) || commit.TreeHash.Size() != hash.Size() {
		return false
	}
	if root == "" {
		return true
	}
	hash = commit.TreeHash
	parts := strings.Split(root, "/")
	for i := 0; ; i++ {
		var tree object.Tree
		if ctx.Err() != nil || !decodeExactGitObject(&reader, hash, plumbing.TreeObject, tree.Decode) {
			return false
		}
		if i == len(parts) {
			return true
		}
		found := false
		for _, entry := range tree.Entries {
			if entry.Name == parts[i] {
				if found || entry.Mode != filemode.Dir {
					return false
				}
				hash, found = entry.Hash, true
			}
		}
		if !found {
			return false
		}
	}
}
