package targetprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/urlutil"
)

const identityInvalidCode = "marketplace.profile.identity-invalid"
const compiledTargetIDCode = "marketplace.profile.compiled-target-id"

type Identity struct {
	TargetID       string `json:"adapter_id" yaml:"adapter_id"`
	SourceID       string `json:"source_id" yaml:"source_id"`
	RevisionDigest string `json:"revision_digest" yaml:"revision_digest"`
}

type Source struct {
	Kind       string
	Origin     string
	Ref        string
	Root       string
	InstanceID string
	RegistryID string
}

// GitProfileIdentity derives the exact identity for profile bytes stored in a registry checkout.
func GitProfileIdentity(targetID, origin, ref, profilePath string, data []byte) (Identity, error) {
	canonicalOrigin, err := gitidentity.CanonicalV1(origin)
	if err != nil {
		// URL parse errors can contain the entire untrusted origin.
		return Identity{}, fmt.Errorf("%s: invalid registry origin", identityInvalidCode)
	}
	digest := sha256.Sum256(data)
	identity := Identity{
		TargetID:       targetID,
		SourceID:       "git:" + encodeComponent(canonicalOrigin) + "@" + encodeComponent(ref) + "#" + encodeComponent(profilePath),
		RevisionDigest: "sha256:" + hex.EncodeToString(digest[:]),
	}
	if err := identity.Validate(); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

func (id Identity) Validate() error {
	invalid := func() error {
		return fmt.Errorf("%s: invalid identity for target %q", identityInvalidCode, id.TargetID)
	}
	if !nameutil.IsTargetIdentifier(id.TargetID) {
		return invalid()
	}
	if target.IsValid(id.TargetID) {
		return fmt.Errorf("%s: target %q is a compiled harness target", compiledTargetIDCode, id.TargetID)
	}
	if !nameutil.IsCanonicalSHA256Digest(id.RevisionDigest) {
		return invalid()
	}
	if _, err := ParseSourceID(id.SourceID); err != nil {
		return invalid()
	}
	return nil
}

func ParseSourceID(raw string) (Source, error) {
	invalid := func() (Source, error) {
		return Source{}, fmt.Errorf("%s: invalid profile source identity", identityInvalidCode)
	}
	if raw == "builtin:agent-marketplace" {
		return Source{Kind: "builtin", Origin: "agent-marketplace"}, nil
	}
	if rest, ok := strings.CutPrefix(raw, "marketplace:"); ok {
		if strings.Count(rest, "#") != 1 {
			return invalid()
		}
		endpointRaw, fieldsRaw, _ := strings.Cut(rest, "#")
		fields := strings.Split(fieldsRaw, "/")
		if len(fields) != 3 {
			return invalid()
		}
		endpoint, ok := decodeComponent(endpointRaw)
		if !ok {
			return invalid()
		}
		instanceID, instanceOK := decodeComponent(fields[0])
		registryID, registryOK := decodeComponent(fields[1])
		root, rootOK := decodeComponent(fields[2])
		if !instanceOK || !registryOK || !rootOK || strings.ContainsAny(instanceID+registryID, "/") || !validRelativePath(root) {
			return invalid()
		}
		canonical, err := urlutil.NormalizeEndpointURL(endpoint)
		if err != nil || canonical != endpoint {
			return invalid()
		}
		return Source{Kind: "marketplace", Origin: endpoint, InstanceID: instanceID, RegistryID: registryID, Root: root}, nil
	}
	if rest, ok := strings.CutPrefix(raw, "git:"); ok {
		if strings.Count(rest, "#") != 1 {
			return invalid()
		}
		originRefRaw, rootRaw, _ := strings.Cut(rest, "#")
		if strings.Count(originRefRaw, "@") != 1 {
			return invalid()
		}
		originRaw, refRaw, _ := strings.Cut(originRefRaw, "@")
		origin, originOK := decodeComponent(originRaw)
		ref, refOK := decodeComponent(refRaw)
		root, rootOK := decodeComponent(rootRaw)
		if !originOK || !refOK || !rootOK || !validRelativePath(root) {
			return invalid()
		}
		canonical, err := gitidentity.CanonicalV1(origin)
		if err != nil || canonical != origin {
			return invalid()
		}
		return Source{Kind: "git", Origin: origin, Ref: ref, Root: root}, nil
	}
	if rest, ok := strings.CutPrefix(raw, "directory:"); ok {
		root, ok := decodeComponent(rest)
		if !ok || !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return invalid()
		}
		return Source{Kind: "directory", Root: root}, nil
	}
	return invalid()
}

func GitProfileSourceID(origin, ref, root string) (string, error) {
	canonical, err := gitidentity.CanonicalV1(origin)
	if err != nil || canonical != origin || ref == "" || !validRelativePath(root) {
		return "", fmt.Errorf("%s: invalid Git profile source", identityInvalidCode)
	}
	return "git:" + encodeComponent(origin) + "@" + encodeComponent(ref) + "#" + encodeComponent(root), nil
}

func DirectoryProfileSourceID(root string) (string, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return "", fmt.Errorf("%s: invalid directory profile source", identityInvalidCode)
	}
	id := DirectoryPackageSourceID(root)
	if _, err := ParseSourceID(id); err != nil {
		return "", err
	}
	return id, nil
}

// DirectoryPackageSourceID encodes an opaque canonical opened root, not a profile ID.
func DirectoryPackageSourceID(root string) string {
	return "directory:" + encodeComponent(root)
}

func decodeComponent(raw string) (string, bool) {
	value, err := url.PathUnescape(raw)
	if err != nil || value == "" || !utf8.ValidString(value) || hasControl(value) || encodeComponent(value) != raw {
		return "", false
	}
	return value, true
}

func encodeComponent(value string) string {
	const hex = "0123456789ABCDEF"
	var encoded strings.Builder
	for _, b := range []byte(value) {
		if b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '.' || b == '_' || b == '~' {
			encoded.WriteByte(b)
		} else {
			encoded.WriteByte('%')
			encoded.WriteByte(hex[b>>4])
			encoded.WriteByte(hex[b&0x0f])
		}
	}
	return encoded.String()
}

func hasControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validRelativePath(value string) bool {
	cleaned := path.Clean(value)
	return value != "" && !path.IsAbs(value) && cleaned == value && cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../")
}
