package tui

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// mkRow creates a row populated with the given skill name + scope flags for tests.
func mkRow(name string, opts ...func(*row)) row {
	r := row{
		Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Name: name, Path: "/cache/" + name}},
	}
	for _, opt := range opts {
		opt(&r)
	}
	return r
}

func withGlobal(r *row) { r.EnabledGlobal = true }

func withProject(r *row) { r.EnabledProject = true }

func withLocal(r *row) { r.EnabledLocal = true }

func withAvailable(r *row) { r.IsAvailable = true }

func withExcluded(r *row) { r.ExcludedLocally = true; r.IsExcluded = true }

func withRequired(r *row) { r.Artifact.Required = true }

func withKind(kind ir.ResourceKind) func(*row) {
	return func(r *row) { r.Artifact.Kind = kind }
}

func withRegistry(url, name string) func(*row) {
	return func(r *row) { r.RegistryURL = url; r.RegistryName = name }
}

func withRegistryMeta(ref, path string) func(*row) {
	return func(r *row) { r.RegistryRef = ref; r.RegistryPath = path }
}

func withMalformed(msg string) func(*row) {
	return func(r *row) { r.IsMalformed = true; r.MalformedMsg = msg }
}

func withDrift(reason materialize.DriftReason) func(*row) {
	return func(r *row) {
		r.DriftItem = &materialize.DriftItem{Name: r.Artifact.Name, Reason: reason}
	}
}

func sectionPaths(items []flatItem) []string {
	var paths []string
	for _, it := range items {
		if it.Kind == flatSection {
			paths = append(paths, it.SectionPath)
		}
	}
	return paths
}
