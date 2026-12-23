package materialize

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"

	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// resourceHookName is the declaration file name, without its extension, of a
// hook that a target installs as its own resource file.
type resourceHookName struct {
	file string
	err  error
}

// resourceHookNames maps work indexes of resource-file hooks to their
// declaration names. The first provider of a name keeps it. Every later
// provider adds a key derived from its source, as hook support directories do,
// so no declaration overwrites another. Names are assigned before compilation:
// a provider that is refused later still holds the name of its installed file.
// The "." separator is not allowed in resource names, so a keyed name never
// equals another hook's own name.
func resourceHookNames(work []skillTarget, repoRoot string) map[int]resourceHookName {
	type identity struct {
		key    outputKey
		folded string
	}
	resourceFiles := make(map[hcc.Target]bool)
	taken := make(map[identity]bool)
	names := make(map[int]resourceHookName)
	for i, w := range work {
		if w.skill.Resource == nil || w.skill.Resource.Kind() != ir.KindHook || w.skill.PluginPackage != nil {
			continue
		}
		uses, known := resourceFiles[w.target]
		if !known {
			uses = hookUsesResourceFiles(w.target)
			resourceFiles[w.target] = uses
		}
		if !uses {
			continue
		}
		name := w.skill.Name
		if w.skill.InstalledName != "" {
			name = w.skill.InstalledName
		}
		id := identity{key: outputKey{target: w.target, machineScope: w.machineScope}, folded: strings.ToLower(name)}
		if !taken[id] {
			taken[id] = true
			names[i] = resourceHookName{file: name}
			continue
		}
		source, err := hookSupportSourceKeyForScope(w, repoRoot)
		sum := sha256.Sum256([]byte(source))
		names[i] = resourceHookName{file: name + "." + hex.EncodeToString(sum[:])[:12], err: err}
	}
	return names
}

// resourceHookDeclarations records the declarations selected for one target
// and scope, so that equal hooks from two providers install once.
type resourceHookDeclarations map[outputKey]map[string][][]byte

// place moves the hook's declaration to its assigned file name. A declaration
// equal to one that another provider of the same hook name already placed is
// dropped, because the target would run it twice.
func (d resourceHookDeclarations) place(key outputKey, hook, file string, artifacts []artifact.Artifact) []artifact.Artifact {
	prefix := resourceInstallDirRel(key.target, ir.KindHook)
	placed := make([]artifact.Artifact, 0, len(artifacts))
	for _, a := range artifacts {
		if a.Fragment || path.Dir(a.Path) != prefix {
			placed = append(placed, a)
			continue
		}
		if containsBytes(d[key][hook], a.Bytes) {
			continue
		}
		if d[key] == nil {
			d[key] = make(map[string][][]byte)
		}
		d[key][hook] = append(d[key][hook], a.Bytes)
		a.Path = path.Join(prefix, file+path.Ext(a.Path))
		placed = append(placed, a)
	}
	return placed
}

func containsBytes(values [][]byte, value []byte) bool {
	for _, existing := range values {
		if bytes.Equal(existing, value) {
			return true
		}
	}
	return false
}
