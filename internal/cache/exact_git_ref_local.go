package cache

import (
	"bytes"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ResolveLocalFileRefCommit resolves ref in a local filesystem Git repository
// (file:// URL or absolute path) to its peeled commit OID without spawning git.
// Returns ("", false) for non-local URLs, ambiguous refs, or any non-canonical
// repository layout so callers can fall back to git ls-remote / git fetch.
func ResolveLocalFileRefCommit(fetchURL, ref string) (string, bool) {
	gitDir, ok := localGitDirForURL(fetchURL)
	if !ok {
		return "", false
	}
	return resolveLocalGitDirRefCommit(gitDir, ref)
}

func localGitDirForURL(fetchURL string) (string, bool) {
	var localPath string
	if strings.HasPrefix(fetchURL, "file://") {
		u, err := url.Parse(fetchURL)
		if err != nil || (u.Host != "" && u.Host != "localhost") {
			return "", false
		}
		localPath = u.Path
	} else if filepath.IsAbs(fetchURL) {
		localPath = fetchURL
	} else {
		return "", false
	}
	if localPath == "" {
		return "", false
	}
	// Check bare repository layout first, then worktree .git directory.
	if isCanonicalGitDir(localPath) {
		return localPath, true
	}
	dotGit := filepath.Join(localPath, ".git")
	if isCanonicalGitDir(dotGit) {
		return dotGit, true
	}
	return "", false
}

func isCanonicalGitDir(dir string) bool {
	if info, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil || !info.Mode().IsRegular() {
		return false
	}
	if info, err := os.Stat(filepath.Join(dir, "objects")); err != nil || !info.IsDir() {
		return false
	}
	return true
}

func resolveLocalGitDirRefCommit(gitDir, ref string) (string, bool) {
	var candidates []string
	if strings.HasPrefix(ref, "refs/") {
		candidates = []string{ref}
	} else {
		candidates = []string{"refs/heads/" + ref, "refs/tags/" + ref}
	}

	var matchedOID string
	matchCount := 0
	for _, fullRef := range candidates {
		oid, found := lookupLocalGitRef(gitDir, fullRef, 0)
		if !found {
			continue
		}
		matchCount++
		matchedOID = oid
	}
	if matchCount != 1 || matchedOID == "" {
		return "", false
	}
	return peelLocalCommitOID(gitDir, matchedOID)
}

func lookupLocalGitRef(gitDir, fullRef string, depth int) (string, bool) {
	if depth > 8 || !strings.HasPrefix(fullRef, "refs/") || strings.Contains(fullRef, "..") {
		return "", false
	}
	// Check loose ref first (Git gives loose refs precedence over packed-refs).
	loosePath := filepath.Join(gitDir, filepath.FromSlash(fullRef))
	if raw, err := os.ReadFile(loosePath); err == nil {
		line := strings.TrimSpace(string(raw))
		if target, ok := strings.CutPrefix(line, "ref: "); ok {
			return lookupLocalGitRef(gitDir, strings.TrimSpace(target), depth+1)
		}
		if isLowerHexOID(line) {
			return line, true
		}
		return "", false
	}
	// Fall back to packed-refs.
	raw, err := os.ReadFile(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return "", false
	}
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		oid, name, ok := strings.Cut(line, " ")
		if !ok || name != fullRef {
			continue
		}
		// If the next line is a peeled OID (^<oid>), prefer it.
		if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "^") {
			peeled := strings.TrimSpace(lines[i+1][1:])
			if isLowerHexOID(peeled) {
				return peeled, true
			}
		}
		if isLowerHexOID(oid) {
			return oid, true
		}
		return "", false
	}
	return "", false
}

func isLowerHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func peelLocalCommitOID(gitDir, oidHex string) (string, bool) {
	algorithm := "sha1"
	oidBytesLen := 20
	if len(oidHex) == 64 {
		algorithm = "sha256"
		oidBytesLen = 32
	}
	objectsDir := filepath.Join(gitDir, "objects")
	if _, err := os.Lstat(filepath.Join(objectsDir, "info", "alternates")); err == nil {
		return "", false
	}
	reader := &localGitObjectReader{
		objectsDir:  objectsDir,
		algorithm:   algorithm,
		oidBytesLen: oidBytesLen,
	}
	defer reader.close()

	curHex := oidHex
	for range 8 {
		rawOID, err := hex.DecodeString(curHex)
		if err != nil {
			return "", false
		}
		objType, data, ok := reader.readObject(rawOID)
		if !ok {
			return "", false
		}
		switch objType {
		case "commit":
			return curHex, true
		case "tag":
			if !bytes.HasPrefix(data, []byte("object ")) {
				return "", false
			}
			rest := data[7:]
			nl := bytes.IndexByte(rest, '\n')
			if nl != len(curHex) {
				return "", false
			}
			next := string(rest[:nl])
			if !isLowerHexOID(next) {
				return "", false
			}
			curHex = next
		default:
			return "", false
		}
	}
	return "", false
}
