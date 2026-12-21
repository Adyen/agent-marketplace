package resolver

import (
	"fmt"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/redact"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// PluginEdge kinds recorded on a resolved plugin selection.
const (
	PluginEdgeDirect     = "direct"
	PluginEdgeCollection = "collection"
)

// PluginEdge is one selection edge: a direct request or a
// collection-to-plugin binding. The plugin-to-member edge set is
// PluginSelection.Members. Source is the configuration layer that authored
// the edge — the layer whose own acquisition lock commits it.
type PluginEdge struct {
	Kind       string
	Collection string
	Source     config.Source
}

// PluginSelection is the resolved selection state of one plugin artifact:
// its selection edges and its members after exact request exclusions.
type PluginSelection struct {
	Edges      []PluginEdge
	Members    []ir.PluginMember
	Exclusions []string
	Delivery   string
}

// PluginMemberDirectSelectionError refuses a leaf locator that names a
// member of a format source; only the plugin itself is selectable.
type PluginMemberDirectSelectionError struct {
	Kind       ir.ResourceKind
	Name       string
	PluginName string
	URL        string
}

func (e *PluginMemberDirectSelectionError) Error() string {
	return fmt.Sprintf("plugin.member-direct-selection: %s %q is a member of plugin/%s at %s; select the plugin instead",
		skill.KindLabel(e.Kind), e.Name, e.PluginName, redact.URL(e.URL))
}

// PluginUnknownExclusionError refuses a plugin request exclusion that names
// no member of the plugin.
type PluginUnknownExclusionError struct {
	PluginName string
	Exclusion  string
	URL        string
}

func (e *PluginUnknownExclusionError) Error() string {
	return fmt.Sprintf("plugin.member.unknown-exclusion: plugin/%s at %s has no member %q",
		e.PluginName, redact.URL(e.URL), e.Exclusion)
}

// PluginUndeclaredSourceError refuses a collection edge authored in one
// configuration layer for a plugin whose providing format source that layer
// does not declare: the selecting layer's own lock holds no format root the
// edge could commit to, so the selection would record in no lock.
type PluginUndeclaredSourceError struct {
	PluginName string
	Collection string
	Selecting  config.Source
	Declaring  config.Source
	URL        string
}

func (e *PluginUndeclaredSourceError) Error() string {
	if e.Declaring == config.SourceUnset {
		return fmt.Sprintf("plugin.selection.undeclared-source: plugin/%s selected via collection %q in the %s layer is provided by a format source no configured layer declares at %s; declare the source in the %s layer to lock the selection",
			e.PluginName, e.Collection, e.Selecting, redact.URL(e.URL), e.Selecting)
	}
	return fmt.Sprintf("plugin.selection.undeclared-source: plugin/%s selected via collection %q in the %s layer is provided by a format source declared only in the %s layer at %s; declare the source in the %s layer to lock the selection",
		e.PluginName, e.Collection, e.Selecting, e.Declaring, redact.URL(e.URL), e.Selecting)
}

// PluginEntryRefusalError reports the diagnostic attached to a catalog entry
// that is not installable (refused source type or duplicate name).
type PluginEntryRefusalError struct {
	Name       string
	URL        string
	Diagnostic *diag.Diagnostic
}

func (e *PluginEntryRefusalError) Error() string {
	if e.Diagnostic != nil && e.Diagnostic.Code != "" {
		return fmt.Sprintf("%s: plugin/%s at %s: %s", e.Diagnostic.Code, e.Name, redact.URL(e.URL), e.Diagnostic.Message)
	}
	return fmt.Sprintf("plugin/%s at %s is not installable", e.Name, redact.URL(e.URL))
}

// pluginMemberIndex maps member kind/name selections to the plugin that
// carries them, for direct-member refusals.
func pluginMemberIndex(entries []catalog.Entry) map[resourceSelection]string {
	var index map[resourceSelection]string
	for _, entry := range entries {
		if entry.Kind != ir.KindPlugin || entry.Plugin == nil {
			continue
		}
		for _, member := range entry.Plugin.Members {
			if member.Resource == nil {
				continue
			}
			if index == nil {
				index = map[resourceSelection]string{}
			}
			index[resourceSelection{kind: member.Resource.Kind(), name: member.Resource.Name()}] = entry.Name
		}
	}
	return index
}

// pluginRequestsFor returns the options of each explicit plugin request for
// name in the entry's ordered decision stream.
func pluginRequestsFor(entry config.RegistryEntry, name string) []config.V4ResourceOptions {
	var out []config.V4ResourceOptions
	for _, decision := range entry.V4Decisions {
		if decision.Action != config.V4SelectionExplicit || decision.Request == nil {
			continue
		}
		if decision.Request.Kind == "plugin" && decision.Request.Name == name {
			out = append(out, decision.Request.Options)
		}
	}
	return out
}

// SelectHostedPlugin applies request options to a verified hosted package.
func SelectHostedPlugin(plugin *ir.Plugin, url string, options config.V4ResourceOptions) (*PluginSelection, error) {
	selection := &PluginSelection{Members: plugin.Members}
	if err := applyPluginRequestOptions(selection, plugin.Name(), url, []config.V4ResourceOptions{options}, nil); err != nil {
		return nil, err
	}
	return selection, nil
}

// applyPluginRequestOptions folds authored request options into the
// selection: exclusions are exact kind/name member locators; unknown entries
// refuse. An external catalog entry's members decode only after its origin
// is acquired, so its exclusions are recorded for validation at lock time
// instead of being matched here.
func applyPluginRequestOptions(selection *PluginSelection, name, url string, options []config.V4ResourceOptions, plugin *catalog.PluginEntry) error {
	var excluded []string
	selection.Delivery = "auto"
	for _, opts := range options {
		excluded = append(excluded, opts.Exclude...)
		if opts.Delivery == "native" || (selection.Delivery != "native" && opts.Delivery == "decompose") {
			selection.Delivery = opts.Delivery
		}
	}
	members := selection.Members
	deferred := plugin != nil && plugin.Source.Kind == "git"
	for _, exclusion := range excluded {
		selection.Exclusions = append(selection.Exclusions, exclusion)
		if deferred {
			continue
		}
		matched := false
		kept := make([]ir.PluginMember, 0, len(members))
		for _, member := range members {
			if catalog.PluginMemberExclusionMatch(exclusion, member) {
				matched = true
				continue
			}
			kept = append(kept, member)
		}
		if !matched && plugin != nil && catalog.PluginInvalidMemberExclusionMatch(exclusion, plugin.Invalid) {
			matched = true
		}
		if !matched {
			return &PluginUnknownExclusionError{PluginName: name, Exclusion: exclusion, URL: url}
		}
		members = kept
	}
	selection.Members = members
	return nil
}
