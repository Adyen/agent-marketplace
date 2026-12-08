package config

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"gopkg.in/yaml.v3"
)

func SetUserMarketplaceExclusion(configPath, endpoint, registrySlug string, kind ir.ResourceKind, name string, excluded bool) error {
	if !isGlobalConfigPath(configPath) {
		return fmt.Errorf("marketplace override requires the user configuration")
	}
	url, err := NormalizeMarketplaceURL(endpoint)
	if err != nil {
		return err
	}
	if kind == ir.KindCollection {
		return v4err("v4.marketplace-runtime-unsupported", "resources.exclude", 0, "Marketplace overrides target individual resources, not collections")
	}
	locator := registrySlug + "/" + v4ResourceKindName(kind) + "/" + name
	if err := validateV4ExclusionForSource(locator, V4SourceMarketplace); err != nil {
		return err
	}
	return withConfigPathLock(configPath, func() error {
		doc, mode, err := readOrInitConfig(configPath)
		if err != nil {
			return err
		}
		root, err := ensureDocumentMapping(doc)
		if err != nil {
			return err
		}
		sources := ensureTopLevelMapping(root, "sources")
		if sources == nil {
			return fmt.Errorf("sources must be a mapping")
		}
		alias := ""
		for i := 0; i+1 < len(sources.Content); i += 2 {
			if sourceURL := findMappingValue(sources.Content[i+1], "marketplace"); sourceURL != nil {
				canonical, err := NormalizeMarketplaceURL(sourceURL.Value)
				if err != nil {
					return err
				}
				if canonical == url {
					alias = sources.Content[i].Value
					break
				}
			}
		}
		if alias == "" {
			if !excluded {
				return nil
			}
			alias = "marketplace-override"
			for i := 2; findMappingValue(sources, alias) != nil; i++ {
				alias = fmt.Sprintf("marketplace-override-%d", i)
			}
			setMappingValue(sources, alias, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "marketplace"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: url},
			}})
		}
		resources := ensureTopLevelMapping(root, "resources")
		if resources == nil {
			return fmt.Errorf("resources must be a mapping")
		}
		group := ensureTopLevelMapping(resources, alias)
		if group == nil {
			return fmt.Errorf("resource group %q must be a mapping", alias)
		}
		sequence := findMappingValue(group, "exclude")
		if sequence == nil && !excluded {
			return nil
		}
		sequence, err = ensureMappingSequence(group, "exclude")
		if err != nil {
			return err
		}
		changed := false
		for i, node := range sequence.Content {
			if node.Value != locator {
				continue
			}
			if excluded {
				return nil
			}
			sequence.Content = append(sequence.Content[:i], sequence.Content[i+1:]...)
			changed = true
			break
		}
		if excluded {
			sequence.Content = append(sequence.Content, scalarNode(locator))
			changed = true
		}
		if !changed {
			return nil
		}
		return writeConfigDocument(configPath, mode, doc)
	})
}

func SetHarnessesInConfig(configPath string, harnesses []string) error {
	if isLocalConfigPath(configPath) {
		return fmt.Errorf("harnesses cannot be set in repository personal config %q", configPath)
	}
	doc, mode, err := readOrInitConfig(configPath)
	if err != nil {
		return err
	}
	root, err := ensureDocumentMapping(doc)
	if err != nil {
		return fmt.Errorf("update config %q: %w", configPath, err)
	}
	targetsNode, harnessesNode := findMappingValue(root, "targets"), findMappingValue(root, "harnesses")
	if targetsNode != nil && harnessesNode != nil {
		return v4err("v4.targets-alias", "targets", targetsNode.Line, "targets and harnesses cannot both be declared")
	}
	key := targetListKey(targetsNode != nil)
	if len(harnesses) == 0 {
		if key == "targets" && !isGlobalConfigPath(configPath) {
			return v4err("v4.harness", "targets", targetsNode.Line, "empty targets lists are valid only in the user root")
		}
		if key != "targets" || !isGlobalConfigPath(configPath) {
			return fmt.Errorf("empty target selection requires targets:; upgrade every reader of this file, rename the key to targets:, and retry")
		}
	}
	sequence, err := ensureTopLevelSequence(root, key)
	if err != nil {
		return fmt.Errorf("update config %q: %w", configPath, err)
	}
	var canonical []string
	if len(harnesses) > 0 {
		existing := make(map[string]bool, len(sequence.Content))
		for _, item := range sequence.Content {
			if item.Kind == yaml.ScalarNode && item.Tag == "!!str" {
				existing[strings.TrimSpace(item.Value)] = true
			}
		}

		// Normalize, dedupe, and reject unknown or non-compiler targets before any
		// file is written, so a typo cannot land in the target harness set.
		var strictErr error
		canonical, strictErr = canonicalCompilerHarnesses(key, harnesses)
		if strictErr != nil {
			normalized := normalizedUniqueValues(harnesses)
			if len(normalized) == 0 {
				return strictErr
			}
			for _, harness := range normalized {
				if !IsSupportedHarness(harness) && !existing[harness] {
					return strictErr
				}
			}
			canonical = normalized
		}
	}

	setSequenceValues(sequence, canonical)
	if err := writeConfigDocument(configPath, mode, doc); err != nil {
		return err
	}
	slog.Debug("target list updated in config", "config_path", configPath, "targets", len(harnesses))
	return nil
}

// SetHarnessesPreservingAdapters updates the compiler harnesses in configPath
// while retaining any non-harness adapter IDs already listed in its targets or
// harnesses sequence.
func SetHarnessesPreservingAdapters(configPath string, harnesses []string) error {
	if isLocalConfigPath(configPath) {
		return fmt.Errorf("harnesses cannot be set in repository personal config %q", configPath)
	}
	merged := append([]string(nil), harnesses...)
	if doc, _, err := readOrInitConfig(configPath); err == nil {
		if root, err := ensureDocumentMapping(doc); err == nil {
			targetsNode, harnessesNode := findMappingValue(root, "targets"), findMappingValue(root, "harnesses")
			var seq *yaml.Node
			switch {
			case targetsNode != nil && harnessesNode == nil && targetsNode.Kind == yaml.SequenceNode:
				seq = targetsNode
			case harnessesNode != nil && targetsNode == nil && harnessesNode.Kind == yaml.SequenceNode:
				seq = harnessesNode
			}
			if seq != nil {
				seen := make(map[string]bool, len(merged))
				for _, h := range merged {
					seen[strings.TrimSpace(h)] = true
				}
				for _, item := range seq.Content {
					if item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
						continue
					}
					v := strings.TrimSpace(item.Value)
					if v == "" || IsSupportedHarness(v) || seen[v] {
						continue
					}
					seen[v] = true
					merged = append(merged, v)
				}
			}
		}
	}
	return SetHarnessesInConfig(configPath, merged)
}
