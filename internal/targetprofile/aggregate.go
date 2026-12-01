package targetprofile

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type AggregateEntry struct {
	Container string
	Key       string
	Value     []byte
}

func DecodeAggregateFragment(profile Profile, kind, aggregate string, raw []byte) ([]AggregateEntry, error) {
	if !aggregateBinding(profile, kind, aggregate) {
		return nil, fmt.Errorf("marketplace.package.fragment-invalid: aggregate is not bound to the package kind")
	}
	declaration := profile.Aggregates[aggregate]
	document, err := jsonc.Parse(declaration.Fragment, raw)
	if err != nil {
		return nil, fmt.Errorf("marketplace.package.fragment-invalid: invalid JSON fragment")
	}
	root := document.Root()
	if root.Kind() != jsonc.KindObject {
		return nil, fmt.Errorf("marketplace.package.fragment-invalid: fragment must be an object")
	}
	allowed := make(map[string]struct{}, len(declaration.Containers))
	for _, pattern := range declaration.Containers {
		allowed[pattern] = struct{}{}
	}
	entries := make([]AggregateEntry, 0)
	for container, values := range root.Members() {
		if !nameutil.IsOwnershipToken(container) || !aggregateContainerAllowed(allowed, container) || values.Kind() != jsonc.KindObject {
			return nil, fmt.Errorf("marketplace.package.fragment-invalid: fragment contains a disallowed or non-object container")
		}
		for key, value := range values.Members() {
			if !ValidProfileEntryKey(key) {
				return nil, fmt.Errorf("marketplace.package.fragment-invalid: entry key is invalid")
			}
			entries = append(entries, AggregateEntry{
				Container: container,
				Key:       key,
				Value:     value.Canonical(),
			})
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("marketplace.package.fragment-invalid: fragment has no keyed entries")
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Container != entries[j].Container {
			return entries[i].Container < entries[j].Container
		}
		return entries[i].Key < entries[j].Key
	})
	return entries, nil
}

func ValidProfileEntryKey(value string) bool {
	return value != "" && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, unicode.IsControl)
}

func aggregateBinding(profile Profile, scopedKind, name string) bool {
	targetID, localKind, ok := nameutil.SplitPlaceKind(scopedKind)
	if !ok || targetID != profile.ID {
		return false
	}
	kind, ok := profile.Kinds[localKind]
	if !ok {
		return false
	}
	for _, aggregate := range kind.Aggregates {
		if aggregate == name {
			return true
		}
	}
	return false
}

func aggregateContainerAllowed(patterns map[string]struct{}, container string) bool {
	if _, ok := patterns[container]; ok {
		return true
	}
	for pattern := range patterns {
		if len(pattern) > 2 && pattern[len(pattern)-2:] == ":*" &&
			len(container) > len(pattern)-1 && container[:len(pattern)-1] == pattern[:len(pattern)-1] {
			return true
		}
	}
	return false
}
