package ingest

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/acquire"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func resolveCheckoutAssessmentProfile(checkout *fsboundary.Dir, origin, ref string, identity targetprofile.Identity) ([]byte, error) {
	source, err := checkoutAssessmentSource(origin, ref, identity)
	if err != nil {
		return nil, err
	}
	raw, _, err := checkout.ReadFile(source.Root, targetprofile.MaxProfileBytes)
	if err != nil {
		return nil, fmt.Errorf("marketplace.profile.unavailable: read profile for %s: %w", identity.TargetID, err)
	}
	if _, err := targetprofile.Parse(raw, identity); err != nil {
		return nil, fmt.Errorf("verify assessment profile %s: %w", identity.TargetID, err)
	}
	return raw, nil
}

func checkoutAssessmentSource(origin, ref string, identity targetprofile.Identity) (targetprofile.Source, error) {
	if err := identity.Validate(); err != nil {
		return targetprofile.Source{}, err
	}
	source, err := targetprofile.ParseSourceID(identity.SourceID)
	if err != nil {
		return targetprofile.Source{}, err
	}
	checkoutOrigin, err := gitidentity.CanonicalV1(origin)
	if source.Kind != "git" || err != nil || source.Origin != checkoutOrigin || source.Ref != ref {
		return targetprofile.Source{}, fmt.Errorf("marketplace.profile.unavailable: %s is not in the current registry checkout", identity.TargetID)
	}
	if err := acquire.ValidateExactPath(source.Root); err != nil {
		return targetprofile.Source{}, fmt.Errorf("marketplace.profile.unavailable: %w", err)
	}
	return source, nil
}

func requirePlaceMirror(registry store.Registry) error {
	if registry.Acquisition != store.AcquisitionMirror {
		return fmt.Errorf("marketplace.package.acquisition-unsupported: place packages require mirror acquisition")
	}
	return nil
}

func NativeCheckoutRoots(registry store.Registry) []string {
	var roots []string
	for _, root := range registry.Roots {
		if root.SourceAdapter != "" {
			roots = append(roots, root.Path)
		}
	}
	return roots
}

type resolvedTargetProfileAssessment struct {
	identity targetprofile.Identity
	raw      []byte
}

func resolveTargetProfileAssessment(checkout *fsboundary.Dir, registry store.Registry, targetID, reference string) (resolvedTargetProfileAssessment, error) {
	builtinID, builtin := strings.CutPrefix(reference, "builtin:")
	if builtin {
		raw, identity, err := targetprofile.BuiltinProfile(builtinID)
		if err != nil {
			return resolvedTargetProfileAssessment{}, err
		}
		return resolvedTargetProfileAssessment{identity: identity, raw: raw}, nil
	}
	raw, _, err := checkout.ReadFile(reference, targetprofile.MaxProfileBytes)
	if err != nil {
		return resolvedTargetProfileAssessment{}, fmt.Errorf("marketplace.profile.unavailable: read profile path %q: %w", reference, err)
	}
	identity, err := targetprofile.GitProfileIdentity(
		targetID, registry.Origins[len(registry.Origins)-1], registry.Ref, reference, raw,
	)
	if err != nil {
		return resolvedTargetProfileAssessment{}, err
	}
	if _, err := targetprofile.Parse(raw, identity); err != nil {
		return resolvedTargetProfileAssessment{}, fmt.Errorf("verify assessment profile: %w", err)
	}
	return resolvedTargetProfileAssessment{identity: identity, raw: raw}, nil
}

func validateTargetProfileAssessmentReference(registry store.Registry, targetID, reference string) (string, error) {
	if !nameutil.IsTargetIdentifier(targetID) {
		return "", fmt.Errorf("registry %q target %q: invalid target identifier", registry.ID, targetID)
	}
	if strings.TrimSpace(reference) == "" {
		return "", fmt.Errorf("registry %q target %q: marketplace.profile.unavailable: empty profile reference", registry.ID, targetID)
	}
	builtinID, builtin := strings.CutPrefix(reference, "builtin:")
	if builtin {
		if builtinID != targetID {
			return "", fmt.Errorf("registry %q target %q: marketplace.profile.unavailable: built-in profile target %q does not match binding", registry.ID, targetID, builtinID)
		}
		return "", nil
	}
	if err := acquire.ValidateExactPath(reference); err != nil {
		return "", fmt.Errorf("registry %q target %q: marketplace.profile.unavailable: %w", registry.ID, targetID, err)
	}
	return reference, nil
}

// PlaceCheckoutPaths returns the exact profile and package paths required by configured place selections for registry.
func PlaceCheckoutPaths(cfg config.Config, registry store.Registry) ([]string, error) {
	var paths []string
	seen := make(map[string]struct{})
	addPath := func(exact string) {
		if exact == "" {
			return
		}
		if _, ok := seen[exact]; ok {
			return
		}
		seen[exact] = struct{}{}
		paths = append(paths, exact)
	}
	bindings := cfg.TargetProfileAssessmentsFor(string(registry.ID))
	for _, targetID := range slices.Sorted(maps.Keys(bindings)) {
		if err := requirePlaceMirror(registry); err != nil {
			return nil, err
		}
		reference := bindings[targetID]
		profilePath, err := validateTargetProfileAssessmentReference(registry, targetID, reference)
		if err != nil {
			return nil, err
		}
		if builtinID, builtin := strings.CutPrefix(reference, "builtin:"); builtin {
			if _, _, err := targetprofile.BuiltinProfile(builtinID); err != nil {
				return nil, fmt.Errorf("registry %q target %q: %w", registry.ID, targetID, err)
			}
		}
		addPath(path.Join("resources", targetID))
		addPath(profilePath)
	}
	for _, selection := range cfg.HostPackageAssessmentProfiles {
		if selection.RegistryID != string(registry.ID) {
			continue
		}
		if err := requirePlaceMirror(registry); err != nil {
			return nil, err
		}
		identity, err := cfg.AssessmentProfileFor(string(registry.ID), selection.Kind, selection.Name)
		if err != nil {
			return nil, err
		}
		if len(registry.Origins) == 0 {
			return nil, fmt.Errorf("marketplace.profile.unavailable: registry %q has no origin", registry.ID)
		}
		sourceID, err := targetprofile.ParseSourceID(identity.SourceID)
		if err != nil {
			return nil, err
		}
		profilePath := ""
		if sourceID.Kind == "builtin" {
			_, expected, err := targetprofile.BuiltinProfile(identity.TargetID)
			if err != nil {
				return nil, err
			}
			if identity != expected {
				return nil, fmt.Errorf("marketplace.profile.digest-mismatch: built-in profile identity does not match target %s", identity.TargetID)
			}
		} else {
			source, err := checkoutAssessmentSource(registry.Origins[len(registry.Origins)-1], registry.Ref, identity)
			if err != nil {
				return nil, err
			}
			profilePath = source.Root
		}
		targetID, localKind, scoped := nameutil.SplitPlaceKind(selection.Kind)
		if !scoped {
			return nil, fmt.Errorf("marketplace.profile.unconfigured: %s/%s is not a scoped place kind", selection.Kind, selection.Name)
		}
		packagePath := path.Join("resources", targetID, localKind, selection.Name)
		for _, exact := range []string{profilePath, packagePath} {
			addPath(exact)
		}
	}
	return paths, nil
}
