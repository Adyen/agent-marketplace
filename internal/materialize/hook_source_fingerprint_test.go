package materialize

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// hookSourceFingerprintVector mirrors one independently calculated case in
// testdata/hook-source-fingerprint-v1.json. The expected digests are committed
// constants: the implementation must match them, never derive them.
type hookSourceFingerprintVector struct {
	Name           string `json:"name"`
	SourceIdentity string `json:"source_identity"`
	InstalledName  string `json:"installed_name"`
	Target         string `json:"target"`
	Scope          string `json:"scope"`
	Definition     struct {
		Path     string `json:"path"`
		BytesB64 string `json:"bytes_b64"`
	} `json:"definition"`
	Support []struct {
		Path     string `json:"path"`
		Mode     string `json:"mode"`
		BytesB64 string `json:"bytes_b64"`
	} `json:"support"`
	Digest string `json:"digest"`
}

type hookSourceFingerprintVectors struct {
	Version        int                           `json:"version"`
	Algorithm      string                        `json:"algorithm"`
	Cases          []hookSourceFingerprintVector `json:"cases"`
	InvariantPairs [][]string                    `json:"invariant_pairs"`
}

func loadHookSourceFingerprintVectors(t *testing.T) hookSourceFingerprintVectors {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hook-source-fingerprint-v1.json"))
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var v hookSourceFingerprintVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	if v.Version != 1 {
		t.Fatalf("vector version = %d, want 1", v.Version)
	}
	if len(v.Cases) == 0 {
		t.Fatal("vectors contain no cases")
	}
	return v
}

// writeFingerprintSource builds a filesystem source layout for one vector and
// returns the absolute path of the hook definition. Support paths are relative
// to the definition's directory, per the spec.
func writeFingerprintSource(t *testing.T, c hookSourceFingerprintVector) (root, defAbs string) {
	t.Helper()
	root = t.TempDir()
	defAbs = filepath.Join(root, filepath.FromSlash(c.Definition.Path))
	defBytes, err := base64.StdEncoding.DecodeString(c.Definition.BytesB64)
	if err != nil {
		t.Fatalf("case %s: decode definition: %v", c.Name, err)
	}
	if err := os.MkdirAll(filepath.Dir(defAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defAbs, defBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	defDir := filepath.Dir(defAbs)
	for _, s := range c.Support {
		data, err := base64.StdEncoding.DecodeString(s.BytesB64)
		if err != nil {
			t.Fatalf("case %s: decode support %s: %v", c.Name, s.Path, err)
		}
		mode, err := strconv.ParseUint(s.Mode, 8, 32)
		if err != nil {
			t.Fatalf("case %s: parse mode %q: %v", c.Name, s.Mode, err)
		}
		p := filepath.Join(defDir, filepath.FromSlash(s.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, os.FileMode(mode)); err != nil {
			t.Fatal(err)
		}
	}
	return root, defAbs
}

// fingerprintVectorInput builds the call input from the source root and the
// committed relative definition path. The definition's absolute path is
// derived inside the implementation: callers never supply it.
func fingerprintVectorInput(c hookSourceFingerprintVector, sourceRoot string) HookSourceFingerprintInput {
	return HookSourceFingerprintInput{
		SourceIdentity: c.SourceIdentity,
		Name:           c.InstalledName,
		Target:         c.Target,
		Scope:          c.Scope,
		SourceRoot:     sourceRoot,
		DefinitionRel:  c.Definition.Path,
	}
}

// spec: hook-native-location-tolerance/source-and-support-changes-invalidate-the-fingerprint
// spec: hook-native-location-tolerance/different-ir-provenance-keeps-the-same-fingerprint
func TestHookSourceFingerprintVectors(t *testing.T) {
	v := loadHookSourceFingerprintVectors(t)
	digests := make(map[string]string, len(v.Cases))
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			root, _ := writeFingerprintSource(t, c)
			got, err := HookSourceFingerprint(fingerprintVectorInput(c, root))
			if err != nil {
				t.Fatalf("HookSourceFingerprint: %v", err)
			}
			if got != c.Digest {
				t.Fatalf("fingerprint = %s, want committed vector %s", got, c.Digest)
			}
			digests[c.Name] = got
		})
	}
	for _, pair := range v.InvariantPairs {
		if len(pair) != 2 {
			t.Fatalf("invariant pair %v must name two cases", pair)
		}
		a, b := digests[pair[0]], digests[pair[1]]
		if a == "" || b == "" {
			t.Fatalf("invariant pair %v references an unknown case", pair)
		}
		if a != b {
			t.Fatalf("cases %s and %s must share the fingerprint (IR provenance is not hashed): %s != %s", pair[0], pair[1], a, b)
		}
	}
}

// hookSourceMirrorFingerprintVector mirrors one independently calculated case
// in testdata/hook-source-fingerprint-mirror-v1.json. Expected digests are
// committed constants: the implementation must match them, never derive them.
type hookSourceMirrorFingerprintVector struct {
	Name          string `json:"name"`
	InstanceID    string `json:"instance_id"`
	RegistryID    string `json:"registry_id"`
	Kind          string `json:"kind"`
	ResourceName  string `json:"resource_name"`
	Digest        string `json:"digest"`
	InstalledName string `json:"installed_name"`
	Target        string `json:"target"`
	Scope         string `json:"scope"`
	Fingerprint   string `json:"fingerprint"`
	ExpectError   bool   `json:"expect_error"`
}

type hookSourceMirrorFingerprintVectors struct {
	Version   int                                 `json:"version"`
	Algorithm string                              `json:"algorithm"`
	Cases     []hookSourceMirrorFingerprintVector `json:"cases"`
	Distinct  [][]string                          `json:"distinct_pairs"`
	DomainSep struct {
		Case               string `json:"case"`
		SourceDomainDigest string `json:"source_domain_digest"`
	} `json:"domain_separation"`
}

func loadHookSourceMirrorFingerprintVectors(t *testing.T) hookSourceMirrorFingerprintVectors {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hook-source-fingerprint-mirror-v1.json"))
	if err != nil {
		t.Fatalf("read mirror vectors: %v", err)
	}
	var v hookSourceMirrorFingerprintVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("parse mirror vectors: %v", err)
	}
	if v.Version != 1 {
		t.Fatalf("mirror vector version = %d, want 1", v.Version)
	}
	if len(v.Cases) == 0 {
		t.Fatal("mirror vectors contain no cases")
	}
	return v
}

func mirrorVectorInput(c hookSourceMirrorFingerprintVector) HookSourceMirrorFingerprintInput {
	return HookSourceMirrorFingerprintInput{
		InstanceID:    c.InstanceID,
		RegistryID:    c.RegistryID,
		Kind:          c.Kind,
		ResourceName:  c.ResourceName,
		Digest:        c.Digest,
		InstalledName: c.InstalledName,
		Target:        c.Target,
		Scope:         c.Scope,
	}
}

// spec: hook-native-location-tolerance/verified-mirror-revision-uses-its-own-fingerprint
// spec: hook-native-location-tolerance/unverified-or-changed-mirror-revision-never-satisfies
func TestHookSourceMirrorFingerprintVectors(t *testing.T) {
	v := loadHookSourceMirrorFingerprintVectors(t)
	digests := make(map[string]string, len(v.Cases))
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := HookSourceMirrorFingerprint(mirrorVectorInput(c))
			if c.ExpectError {
				if err == nil || got != "" {
					t.Fatalf("fingerprint = %q err = %v, want failure", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("HookSourceMirrorFingerprint: %v", err)
			}
			if got != c.Fingerprint {
				t.Fatalf("fingerprint = %s, want committed vector %s", got, c.Fingerprint)
			}
			digests[c.Name] = got
		})
	}
	for _, pair := range v.Distinct {
		if len(pair) != 2 {
			t.Fatalf("distinct pair %v must name two cases", pair)
		}
		a, b := digests[pair[0]], digests[pair[1]]
		if a == "" || b == "" {
			t.Fatalf("distinct pair %v references an unknown case", pair)
		}
		if a == b {
			t.Fatalf("cases %s and %s must not share the fingerprint", pair[0], pair[1])
		}
	}
	// Domain separation: hashing the identical field tuple under the
	// source-tree domain yields the committed cross-domain digest, which the
	// mirror fingerprint must never equal.
	base := digests[v.DomainSep.Case]
	if base == "" {
		t.Fatalf("domain separation references unknown case %q", v.DomainSep.Case)
	}
	if v.DomainSep.SourceDomainDigest == "" || base == v.DomainSep.SourceDomainDigest {
		t.Fatalf("mirror fingerprint %q collides with the source-domain digest %q", base, v.DomainSep.SourceDomainDigest)
	}
}
