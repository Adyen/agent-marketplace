package cache

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/storer"
)

func exactGitAttributePaths(ctx context.Context) (paths [2]string) {
	output, err := exactGitOutputWithContext(ctx, "", "--git-dir=/dev/null", "var", "-l")
	if err != nil {
		return paths
	}
	for _, line := range strings.Split(output, "\n") {
		for i, name := range [2]string{"GIT_ATTR_SYSTEM", "GIT_ATTR_GLOBAL"} {
			if !strings.HasPrefix(strings.TrimSpace(line), name) {
				continue
			}
			path, ok := strings.CutPrefix(line, name+"=")
			if !ok || paths[i] != "" || !filepath.IsAbs(path) || strings.TrimSpace(path) != path ||
				strings.IndexFunc(path, func(r rune) bool { return r < ' ' || r == 127 }) >= 0 {
				return [2]string{}
			}
			paths[i] = path
		}
	}
	return paths
}

func exactGitStageAttributePaths(ctx context.Context) [2]string {
	if scope := exactGitVerificationScopeFrom(ctx); scope != nil {
		scope.attributeProbe.Do(func() { scope.attributePaths = exactGitAttributePaths(ctx) })
		return scope.attributePaths
	}
	return exactGitAttributePaths(ctx)
}

func exactGitExternalAttributesAbsent(ctx context.Context, paths [2]string) bool {
	for _, path := range paths {
		if path == "" {
			return false
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return ctx.Err() == nil
}

func stageExactGitSnapshotLocal(ctx context.Context, stage, store string, oid GitOID, root string) bool {
	state, ok := readExactGitLocalState(store, true)
	if !ok || ctx.Err() != nil {
		return false
	}
	reader := openExactGitObjectReader(state, oid)
	if reader == nil {
		return false
	}
	defer func() { _ = reader.root.Close() }()
	defer reader.close()
	paths := exactGitStageAttributePaths(ctx)
	if !exactGitExternalAttributesAbsent(ctx, paths) {
		return false
	}
	repo, err := git.PlainOpen(stage)
	if err != nil {
		return false
	}
	defer func() { _ = repo.Close() }()
	hash := plumbing.NewHash(oid.Hex())
	copier := exactGitStageCopy{ctx, reader, repo.Storer, make(map[plumbing.Hash]plumbing.ObjectType), make(map[plumbing.Hash]exactGitTreeSize)}
	if !copier.history(hash) {
		return false
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return false
	}
	if root == "." {
		return exactGitExternalAttributesAbsent(ctx, paths) &&
			worktree.Checkout(&git.CheckoutOptions{Hash: hash, Force: true}) == nil &&
			exactGitExternalAttributesAbsent(ctx, paths)
	}
	commit, err := repo.CommitObject(hash)
	if err != nil {
		return false
	}
	tree, err := commit.Tree()
	if err != nil {
		return false
	}
	entry, err := tree.FindEntry(root)
	if err != nil || entry.Mode != filemode.Dir || ctx.Err() != nil {
		return false
	}
	if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.HEAD, hash)); err != nil {
		return false
	}
	// The library matches sparse directories by prefix. Validate the exact
	// tree entry above, then include the separator so siblings cannot match.
	return exactGitExternalAttributesAbsent(ctx, paths) && worktree.Reset(&git.ResetOptions{
		Commit: hash, Mode: git.MergeReset, SparseDirs: []string{root + "/"}, SkipSparseDirValidation: true,
	}) == nil && exactGitExternalAttributesAbsent(ctx, paths)
}

type exactGitTreeSize struct{ depth, entries int }

type exactGitStageCopy struct {
	ctx    context.Context
	source *localGitObjectReader
	dest   storer.EncodedObjectStorer
	copied map[plumbing.Hash]plumbing.ObjectType
	trees  map[plumbing.Hash]exactGitTreeSize
}

func (c *exactGitStageCopy) object(hash plumbing.Hash, kind plumbing.ObjectType, check func(verifiedGitObject) bool) bool {
	if c.ctx.Err() != nil {
		return false
	}
	if previous, ok := c.copied[hash]; ok {
		return previous == kind
	}
	obj, ok := readVerifiedExactGitObject(c.source, hash, kind)
	if !ok || (check != nil && !check(obj)) || c.ctx.Err() != nil {
		return false
	}
	if written, err := c.dest.SetEncodedObject(obj); err != nil || written != hash {
		return false
	}
	c.copied[hash] = kind
	return true
}

func (c *exactGitStageCopy) history(head plumbing.Hash) bool {
	pending := []plumbing.Hash{head}
	for len(pending) != 0 {
		last := len(pending) - 1
		hash := pending[last]
		pending = pending[:last]
		if !c.object(hash, plumbing.CommitObject, func(obj verifiedGitObject) bool {
			var commit object.Commit
			rawTree, ok := parseGitCommitTreeOID(obj.data, c.source.oidBytesLen)
			if !ok || commit.Decode(obj) != nil || !bytes.Equal(rawTree, commit.TreeHash.Bytes()) || !c.tree(commit.TreeHash, 0) {
				return false
			}
			pending = append(pending, commit.ParentHashes...)
			return true
		}) {
			return false
		}
	}
	return true
}

func (c *exactGitStageCopy) tree(hash plumbing.Hash, depth int) bool {
	const maxEntries = maxLocalGitObjectBytes / 32
	if depth+c.trees[hash].depth > 256 {
		return false
	}
	return c.object(hash, plumbing.TreeObject, func(obj verifiedGitObject) bool {
		var tree object.Tree
		if tree.Decode(obj) != nil || len(tree.Entries) > maxEntries || tree.Validate() != nil {
			return false
		}
		names := make(map[string]struct{}, len(tree.Entries))
		size := exactGitTreeSize{entries: len(tree.Entries)}
		data := obj.data
		for _, entry := range tree.Entries {
			name := entry.Name
			folded := strings.ToLower(name)
			if _, alias := names[folded]; alias || folded == ".gitattributes" ||
				strings.ContainsAny(name, `\:~`) || strings.TrimRight(name, ". ") != name ||
				strings.IndexFunc(name, func(r rune) bool { return r >= 127 }) >= 0 {
				return false
			}
			names[folded] = struct{}{}

			// Decode normalizes mode bits. Admit only the original modes
			// that the exact snapshot verifier handles directly.
			mode, rest, _ := bytes.Cut(data, []byte(" "))
			data = rest[len(name)+1+c.source.oidBytesLen:]
			switch string(mode) {
			case "40000":
				if !c.tree(entry.Hash, depth+1) {
					return false
				}
				child := c.trees[entry.Hash]
				size.depth = max(size.depth, child.depth+1)
				size.entries += child.entries
			case "100644", "100755", "120000":
				if !c.object(entry.Hash, plumbing.BlobObject, nil) {
					return false
				}
			default:
				return false
			}
			// Bound expansion of shared subtrees before go-git builds its
			// path index. Even the smallest index entry takes > 32 bytes.
			if size.entries > maxEntries {
				return false
			}
		}
		c.trees[hash] = size
		return true
	})
}
