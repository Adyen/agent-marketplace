package targetprofile

import (
	"fmt"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"gopkg.in/yaml.v3"
)

// PackageRequirement is a same-target package coordinate declared by a place package.
type PackageRequirement struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// ParsePackageRequirements validates the prerequisites declared by a place package.
func ParsePackageRequirements(packageKind, packageName string, items []yaml.Node) ([]PackageRequirement, error) {
	targetID, _, _ := nameutil.SplitPlaceKind(packageKind)
	requirements := make([]PackageRequirement, 0, len(items))
	for i, item := range items {
		requirement, ok := parsePackageRequirement(item)
		requiredTarget, _, scoped := nameutil.SplitPlaceKind(requirement.Kind)
		if !ok || !scoped || requiredTarget != targetID ||
			!nameutil.IsPlacePackageName(requirement.Name) ||
			(requirement.Kind == packageKind && requirement.Name == packageName) {
			return nil, fmt.Errorf(
				"marketplace.package.prerequisites-invalid: %s/%s requirement %d must name another same-target scoped package without registry or path hints",
				packageKind, packageName, i+1,
			)
		}
		requirements = append(requirements, requirement)
	}
	return requirements, nil
}

func parsePackageRequirement(node yaml.Node) (req PackageRequirement, ok bool) {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag != "!!str" {
			return req, false
		}
		req.Kind, req.Name, ok = strings.Cut(node.Value, ":")
		return req, ok
	case yaml.MappingNode:
		if len(node.Content) != 4 {
			return req, false
		}
		for i := 0; i < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" ||
				value.Kind != yaml.ScalarNode || value.Tag != "!!str" || value.Value == "" {
				return req, false
			}
			switch key.Value {
			case "kind":
				if req.Kind != "" {
					return req, false
				}
				req.Kind = value.Value
			case "name":
				if req.Name != "" {
					return req, false
				}
				req.Name = value.Value
			default:
				return req, false
			}
		}
		return req, req.Kind != "" && req.Name != ""
	default:
		return req, false
	}
}
