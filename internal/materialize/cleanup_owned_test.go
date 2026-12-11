package materialize

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func ownedCleanupDiskState(t *testing.T, file *RepairFile) map[string][]byte {
	t.Helper()
	state := map[string][]byte{}
	for _, root := range []string{file.AbsFile(), filepath.Dir(file.store.StateFile()), file.store.SafetyBackupDir(file.Rel)} {
		info, err := os.Stat(root)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() {
			data, err := os.ReadFile(root)
			if err != nil {
				t.Fatal(err)
			}
			state[root] = data
			continue
		}
		err = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state[path] = data
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	parent := filepath.Dir(file.AbsFile())
	entries, err := os.ReadDir(parent)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	prefix := filepath.Base(file.AbsFile()) + ".am-staged-"
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("unexpected staging entry %q with mode %v", entry.Name(), info.Mode())
		}
		path := filepath.Join(parent, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		state[path] = data
	}
	return state
}

func requireOwnedCleanupDiskState(t *testing.T, file *RepairFile, before map[string][]byte) {
	t.Helper()
	if after := ownedCleanupDiskState(t, file); !reflect.DeepEqual(before, after) {
		t.Fatalf("refused cleanup changed disk state: before=%#v after=%#v", before, after)
	}
}

func cleanupMCPSelection(target hcc.Target, names ...string) []resolver.ResolvedArtifact {
	resolved := make([]resolver.ResolvedArtifact, 0, len(names))
	for _, name := range names {
		source := config.RepoCommitted
		if target == hcc.TargetCodex {
			source = config.UserPersonal
		}
		resolved = append(resolved, resolver.ResolvedArtifact{Entry: catalog.Entry{Name: name, Kind: ir.KindMcpServer, Resource: ir.NewMcpServer(name, name+"-binary", nil, nil, nil, ir.SourceRef{})}, Source: source, Harnesses: []hcc.Target{target}})
	}
	return resolved
}
