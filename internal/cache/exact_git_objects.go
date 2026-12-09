package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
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
	repo, err := initExactGitRepository(ctx, stage, algorithm, true)
	if err != nil {
		return err
	}
	if err := repo.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publishRenamedDirectory(stage, store, syncExactGitDirectory)
}

func initExactGitRepository(ctx context.Context, stage, algorithm string, bare bool) (*git.Repository, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	format, version, extension := gitformat.SHA1, "0", ""
	if algorithm == "sha256" {
		format, version, extension = gitformat.SHA256, "1", "[extensions]\n\tobjectformat = sha256\n"
	}
	repo, err := git.PlainInit(stage, bare, git.WithObjectFormat(format))
	if err != nil {
		return nil, err
	}
	config := filepath.Join(stage, "config")
	if !bare {
		config = filepath.Join(stage, ".git", "config")
	}
	data := "[core]\n\trepositoryformatversion = " + version + "\n\tfilemode = true\n\tbare = " + strconv.FormatBool(bare) + "\n" + extension
	if err := writeExactGitRepositoryConfig(ctx, config, data); err != nil {
		_ = repo.Close()
		return nil, err
	}
	return repo, nil
}

func writeExactGitRepositoryConfig(ctx context.Context, config, data string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Chmod(config, 0o600); err != nil {
		return err
	}
	return os.WriteFile(config, []byte(data), 0o600)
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

func readVerifiedExactGitObject(r *localGitObjectReader, hash plumbing.Hash, kind plumbing.ObjectType) (verifiedGitObject, bool) {
	if hash.Size() != r.oidBytesLen || hash.IsZero() {
		return verifiedGitObject{}, false
	}
	typ, data, ok := r.readObject(hash.Bytes(), 0)
	return verifiedGitObject{hash, kind, data}, ok && typ == kind.String()
}

func decodeExactGitObject(r *localGitObjectReader, hash plumbing.Hash, kind plumbing.ObjectType, decode func(plumbing.EncodedObject) error) bool {
	obj, ok := readVerifiedExactGitObject(r, hash, kind)
	return ok && decode(obj) == nil
}

func openExactGitObjectReader(state exactGitLocalState, oid GitOID) (reader *localGitObjectReader) {
	if state.objectFormat != oid.Algorithm() {
		return nil
	}
	dir, err := os.OpenRoot(state.gitDir)
	if err != nil {
		return nil
	}
	defer func() {
		if reader == nil {
			_ = dir.Close()
		}
	}()
	for _, name := range []string{".git", "commondir", "refs/replace", "shallow", "info/grafts", "objects/info/http-alternates"} {
		if _, err := dir.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	for _, name := range []string{"objects", "objects/info", "refs"} {
		if info, err := dir.Lstat(name); err != nil || !info.IsDir() {
			return nil
		}
	}
	if !errors.Is(statExactGitAlternates(dir.Lstat, "objects"), os.ErrNotExist) {
		return nil
	}
	boundary, err := fsboundary.RootDirectory(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = boundary.Close() }()
	packed, _, err := boundary.ReadFile("packed-refs", maxLocalGitObjectBytes)
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || bytes.Contains(packed, []byte(" refs/replace/")) {
		return nil
	}
	head, _, err := boundary.ReadFile("HEAD", 1024)
	ref, symbolic := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: ")
	if err != nil || !symbolic || !strings.HasPrefix(ref, "refs/") || plumbing.ReferenceName(ref).Validate() != nil {
		return nil
	}
	return &localGitObjectReader{root: dir, objectsDir: "objects", algorithm: oid.Algorithm(), oidBytesLen: len(oid.Hex()) / 2}
}

func inspectExactGitLocalObject(ctx context.Context, state exactGitLocalState, oid GitOID, root string) bool {
	reader := openExactGitObjectReader(state, oid)
	if reader == nil {
		return false
	}
	defer func() { _ = reader.root.Close() }()
	defer reader.close()
	hash := plumbing.NewHash(oid.Hex())
	var commit object.Commit
	if !decodeExactGitObject(reader, hash, plumbing.CommitObject, commit.Decode) || commit.TreeHash.Size() != hash.Size() {
		return false
	}
	if root == "" {
		return true
	}
	hash = commit.TreeHash
	parts := strings.Split(root, "/")
	for i := 0; ; i++ {
		var tree object.Tree
		if ctx.Err() != nil || !decodeExactGitObject(reader, hash, plumbing.TreeObject, tree.Decode) {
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
