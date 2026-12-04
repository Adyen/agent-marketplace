package materialize

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
	targetmeta "github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
)

type nativeHookBackup struct {
	rel string
	abs string
}

type nativeHookAggregateSnapshot struct {
	abs        string
	rel        string
	raw        []byte
	generation dependencytxn.Generation
	mode       fs.FileMode
}

type nativeHookSupportAuthority struct {
	cleanSources map[string]bool
	assertions   []dependencytxn.DesiredFile
}

type nativeHookSupportInstaller struct {
	key     outputKey
	install func(context.Context, bool, nativeHookSupportAuthority) (bool, *portableState, error)
}

type nativeHookManifestCommit struct {
	state       *portableState
	participant dependencytxn.DesiredFile
}

type nativeHookTransactionExtras struct {
	originalNative        *nativeHookAggregateSnapshot
	nextBytes             []byte
	nextSet               bool
	plan                  ownedJSONPatch
	planSet               bool
	participants          []dependencytxn.DesiredFile
	assertions            []dependencytxn.DesiredFile
	retiredMutations      []ownership.Mutation
	retiredSatisfactions  map[string][]ownership.HookSatisfaction
	manifestCommits       []nativeHookManifestCommit
	backups               []nativeHookBackup
	commitOptions         []dependencytxn.Option
	beforeNativeAssertion func() error
	diagnostics           []diag.Diagnostic
	hookChanges           []HookChange
	pending               bool
	refused               bool
}

type nativeHookFinalizer func(context.Context, *ownership.Store, outputKey, string, ownedJSONFileSpec, string, []byte, error, *jsonc.Document, ownedJSONPatch, ownership.Proof, error, bool, bool) (nativeHookTransactionExtras, error)

func nativeHookAggregateSnapshotAtPlan(abs, rel string, raw []byte, readErr error) (*nativeHookAggregateSnapshot, error) {
	live, generation, mode, err := dependencytxn.ReadSnapshot(abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, abs)
	}
	if errors.Is(readErr, os.ErrNotExist) {
		if generation.Exists {
			return nil, fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, abs)
		}
		return &nativeHookAggregateSnapshot{abs: abs, rel: rel, generation: generation, mode: mode}, nil
	}
	if readErr != nil {
		return nil, readErr
	}
	if !generation.Exists || !bytes.Equal(live, raw) {
		return nil, fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, abs)
	}
	return &nativeHookAggregateSnapshot{
		abs: abs, rel: rel, raw: append([]byte(nil), raw...), generation: generation, mode: mode,
	}, nil
}

func nativeHookAggregateSnapshotMatches(snapshot *nativeHookAggregateSnapshot, live []byte, generation dependencytxn.Generation, mode fs.FileMode) bool {
	if snapshot == nil {
		return true
	}
	if generation != snapshot.generation {
		return false
	}
	if !snapshot.generation.Exists {
		return true
	}
	return bytes.Equal(live, snapshot.raw) && mode.Perm() == snapshot.mode.Perm()
}

func revalidateNativeHookAggregateSnapshot(snapshot *nativeHookAggregateSnapshot) error {
	if snapshot == nil {
		return nil
	}
	live, generation, mode, err := dependencytxn.ReadSnapshot(snapshot.abs)
	if err != nil {
		return fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, snapshot.abs)
	}
	if !nativeHookAggregateSnapshotMatches(snapshot, live, generation, mode) {
		return fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, snapshot.abs)
	}
	return nil
}

func nativeHookCleanSupportSources(file ownedJSONFileSpec, raw []byte, proof ownership.Proof, proofErr error) (map[string]bool, error) {
	clean := make(map[string]bool)
	if proofErr != nil || len(raw) == 0 {
		return clean, nil
	}
	doc, err := jsonc.Parse(file.rel, raw)
	if err != nil {
		return clean, fmt.Errorf("parse current native hook file: %w", err)
	}
	container, _, err := ownedJSONContainerNode(doc, file)
	if err != nil || container == nil {
		return clean, err
	}
	existing, err := ownedJSONExistingEntries(file, container)
	if err != nil {
		return nil, err
	}
	current := make(map[ownership.EntryID]string, len(existing))
	duplicates := make(map[ownership.EntryID]bool)
	for _, entry := range existing {
		id := entry.value.ID
		if _, ok := current[id]; ok {
			duplicates[id] = true
		}
		current[id] = entry.value.ValueDigest
	}
	ids := proof.OwnedIDs()
	sources := make(map[string]ownership.HookSourceEvidence)
	for _, id := range ids {
		if id.Kind != ownership.KindHook {
			continue
		}
		entry, ok := proof.Entry(id)
		if !ok {
			continue
		}
		if entry.Resource != "" && entry.SourceDigest != "" {
			pair := ownership.HookSourceEvidence{Resource: entry.Resource, SourceDigest: entry.SourceDigest}
			sources[hookSupportOwnerID(pair.Resource, pair.SourceDigest)] = pair
		}
		for _, pair := range entry.SourceEvidence {
			if pair.Resource != "" && pair.SourceDigest != "" {
				sources[hookSupportOwnerID(pair.Resource, pair.SourceDigest)] = pair
			}
		}
	}
	for key, pair := range sources {
		matches := 0
		complete := true
		for _, id := range ids {
			if !proof.HasHookSource(id, pair.Resource, pair.SourceDigest) {
				continue
			}
			matches++
			valueDigest, ok := current[id]
			if !ok || duplicates[id] || proof.Classify(id, valueDigest) != ownership.StatusOwnedClean {
				complete = false
			}
		}
		if matches > 0 && complete {
			clean[key] = true
		}
	}
	return clean, nil
}

func nativeHookSupportPreflightCleanSources(key outputKey, repoRoot string) (map[string]bool, error) {
	destination, file, err := nativeHookJSONLayout(key, repoRoot)
	if err != nil {
		return nil, err
	}
	raw, err := ownership.ReadAggregateFileAt(destination.Root, file.rel)
	if errors.Is(err, os.ErrNotExist) {
		raw, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	store, err := ownership.Open(destination.Root)
	if err != nil {
		return nil, err
	}
	proof, proofErr := store.Proof(file.rel)
	return nativeHookCleanSupportSources(file, raw, proof, proofErr)
}

func nativeHookSupportProofsEqual(left, right ownership.Proof) bool {
	if left.File() != right.File() || left.Generation() != right.Generation() || left.ContentDigest() != right.ContentDigest() {
		return false
	}
	leftIDs := left.OwnedIDs()
	rightIDs := right.OwnedIDs()
	if !reflect.DeepEqual(leftIDs, rightIDs) {
		return false
	}
	for _, id := range leftIDs {
		leftEntry, leftOK := left.Entry(id)
		rightEntry, rightOK := right.Entry(id)
		if !leftOK || !rightOK || !reflect.DeepEqual(leftEntry, rightEntry) {
			return false
		}
	}
	return reflect.DeepEqual(left.HookSatisfactions(), right.HookSatisfactions())
}

func nativeHookSupportProofStateAssertion(store *ownership.Store, rel string, planningProof ownership.Proof) (dependencytxn.DesiredFile, error) {
	if store == nil {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: native hook ownership store is unavailable", dependencytxn.ErrGenerationConflict)
	}
	statePath := store.StateFile()
	beforeBytes, beforeGeneration, beforeMode, err := dependencytxn.ReadSnapshot(statePath)
	if err != nil {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: snapshot native hook ownership state: %v", dependencytxn.ErrGenerationConflict, err)
	}
	freshProof, err := store.Proof(rel)
	if err != nil {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: reload native hook ownership proof: %v", dependencytxn.ErrGenerationConflict, err)
	}
	afterBytes, afterGeneration, afterMode, err := dependencytxn.ReadSnapshot(statePath)
	if err != nil {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: recheck native hook ownership state: %v", dependencytxn.ErrGenerationConflict, err)
	}
	if !beforeGeneration.Exists || beforeGeneration != afterGeneration || beforeMode != afterMode ||
		!bytes.Equal(beforeBytes, afterBytes) || !nativeHookSupportProofsEqual(planningProof, freshProof) {
		return dependencytxn.DesiredFile{}, fmt.Errorf("%w: native hook ownership proof changed before support publication", dependencytxn.ErrGenerationConflict)
	}
	return dependencytxn.DesiredFile{
		Path: statePath, Expected: afterGeneration, ExpectedMode: afterMode,
		Bytes: afterBytes, Mode: afterMode,
	}, nil
}

func nativeHookSupportSnapshotAssertion(snapshot *nativeHookAggregateSnapshot) dependencytxn.DesiredFile {
	assertion := dependencytxn.DesiredFile{Path: snapshot.abs, Expected: snapshot.generation, ExpectedMode: snapshot.mode}
	if snapshot.generation.Exists {
		assertion.Bytes = append([]byte(nil), snapshot.raw...)
		assertion.Mode = snapshot.mode
	} else {
		assertion.Delete = true
	}
	return assertion
}

func nativeHookActivationFinalizer(key outputKey, repoRoot string, mcpEntries, previewMCPEntries []ownedJSONEntry, mcpIncomplete bool, markMCPIncomplete func(), mcpDiagnostics *[]diag.Diagnostic, supportInstallers ...nativeHookSupportInstaller) nativeHookFinalizer {
	return func(ctx context.Context, store *ownership.Store, _ outputKey, outDir string, file ownedJSONFileSpec, nativeAbs string, nativeRaw []byte, nativeReadErr error, doc *jsonc.Document, plan ownedJSONPatch, proof ownership.Proof, proofErr error, incomplete, dryRun bool) (nativeHookTransactionExtras, error) {
		extras := nativeHookTransactionExtras{}
		nativeSnapshot, snapshotErr := nativeHookAggregateSnapshotAtPlan(nativeAbs, file.rel, nativeRaw, nativeReadErr)
		if snapshotErr != nil {
			extras.refused = true
			if errors.Is(snapshotErr, dependencytxn.ErrGenerationConflict) {
				return extras, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: file.rel}, snapshotErr)
			}
			return extras, snapshotErr
		}
		extras.originalNative = nativeSnapshot
		if nativeHookSharesMCPRoute(key, repoRoot) {
			if proofErr != nil && !errors.Is(proofErr, ownership.ErrStateMissing) {
				return nativeHookTransactionExtras{refused: true, diagnostics: []diag.Diagnostic{{Code: "materialize.write.error", Severity: diag.SeverityError, Target: string(key.target), Message: "shared native ownership state is unavailable; aggregate was left unchanged"}}}, nil
			}
			mcpDoc, cloneErr := jsonc.Parse(file.rel, doc.Bytes())
			var mcpPlan ownedJSONPatch
			var mcpDiags []diag.Diagnostic
			mcpErr := cloneErr
			if mcpErr == nil {
				mcpPlan, mcpDiags, mcpErr = planGeminiMCPContainer(mcpDoc, key, outDir, file, mcpEntries, previewMCPEntries, proof, proofErr, mcpIncomplete)
			}
			if mcpErr != nil {
				if markMCPIncomplete != nil {
					markMCPIncomplete()
				}
				diagnostic := nativeHookMCPDiagnostic(key, mcpErr)
				extras.diagnostics = append(extras.diagnostics, diagnostic)
				if mcpDiagnostics != nil {
					*mcpDiagnostics = append(*mcpDiagnostics, diagnostic)
				}
				extras.plan = plan
				extras.planSet = true
			} else {
				extras.diagnostics = append(extras.diagnostics, mcpDiags...)
				extras.nextBytes = mcpDoc.Bytes()
				extras.nextSet = true
				extras.plan = combineOwnedJSONPatches(plan, mcpPlan)
				extras.planSet = true
			}
		}
		declaration, err := nativeHookAggregateForScope(targetmeta.Target(key.target), key.machineScope)
		if err != nil {
			extras.refused = true
			extras.diagnostics = append(extras.diagnostics, nativeHookLegacyRefusal(key))
			return extras, nil
		}
		expectedEvents := make(map[string]bool)
		for _, entry := range plan.owned {
			if entry.Kind == ownership.KindHook {
				expectedEvents[entry.Container] = true
			}
		}
		for _, entry := range plan.satisfied {
			if entry.kind == ownership.KindHook {
				expectedEvents[entry.container] = true
			}
		}
		var legacySnapshots []*nativeHookAggregateSnapshot
		for _, declaredLegacy := range declaration.file.Legacy {
			legacyRel := path.Join(declaration.partition.Prefix, declaredLegacy)
			legacyAbs := filepath.Join(outDir, filepath.FromSlash(legacyRel))
			legacyParent := path.Dir(legacyRel)
			if legacyParent != "." {
				if _, err := validatePortableOutputDir(outDir, legacyParent); err != nil {
					extras.refused = true
					extras.diagnostics = append(extras.diagnostics, nativeHookLegacyRefusal(key))
					return extras, nil
				}
			}
			// The legacy file could not be surveyed safely for a
			// surviving managed twin: fail this target closed so the
			// merge can neither rewrite nor delete those bytes.
			legacyRaw, readErr := ownership.ReadAggregateFileAt(outDir, legacyRel)
			if errors.Is(readErr, os.ErrNotExist) {
				snapshot, snapshotErr := nativeHookAggregateSnapshotAtPlan(legacyAbs, legacyRel, nil, readErr)
				if snapshotErr != nil {
					extras.refused = true
					return extras, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: legacyRel}, snapshotErr)
				}
				legacySnapshots = append(legacySnapshots, snapshot)
				extras.assertions = append(extras.assertions, dependencytxn.DesiredFile{Path: legacyAbs, Expected: snapshot.generation, Delete: true})
				continue
			}
			if readErr != nil {
				extras.refused = true
				extras.diagnostics = append(extras.diagnostics, nativeHookLegacyRefusal(key))
				return extras, nil
			}
			legacyDoc, parseErr := jsonc.Parse(legacyRel, legacyRaw)
			if parseErr != nil {
				extras.refused = true
				extras.diagnostics = append(extras.diagnostics, nativeHookLegacyRefusal(key))
				return extras, nil
			}
			next, changed, deleteFile, removals, patchErr := nativeHookLegacyPatch(legacyDoc, declaration.file.EffectiveLegacyMember(), expectedEvents)
			if patchErr != nil {
				extras.refused = true
				extras.diagnostics = append(extras.diagnostics, nativeHookLegacyRefusal(key))
				return extras, nil
			}
			snapshot, snapshotErr := nativeHookAggregateSnapshotAtPlan(legacyAbs, legacyRel, legacyRaw, nil)
			if snapshotErr != nil {
				extras.refused = true
				return extras, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: legacyRel}, snapshotErr)
			}
			legacySnapshots = append(legacySnapshots, snapshot)
			if !incomplete && changed {
				participant := dependencytxn.DesiredFile{Path: legacyAbs, Expected: snapshot.generation, ExpectedMode: snapshot.mode}
				if deleteFile {
					participant.Delete = true
				} else {
					participant.Bytes = next
					participant.Mode = snapshot.mode
				}
				extras.participants = append(extras.participants, participant)
				extras.backups = append(extras.backups, nativeHookBackup{rel: legacyRel, abs: legacyAbs})
				for _, removal := range removals {
					extras.hookChanges = append(extras.hookChanges, HookChange{
						Target:       key.target,
						MachineScope: key.machineScope,
						File:         legacyAbs,
						Event:        removal.event,
						Matcher:      removal.matcher,
						Before:       removal.before,
					})
				}
				extras.pending = true
			} else {
				extras.assertions = append(extras.assertions, dependencytxn.DesiredFile{
					Path: legacyAbs, Expected: snapshot.generation, ExpectedMode: snapshot.mode,
					Bytes: append([]byte(nil), snapshot.raw...), Mode: snapshot.mode,
				})
			}
		}
		for _, retired := range declaration.file.RetiredNative {
			retiredSnapshot, retiredErr := reconcileRetiredNativeHookFile(store, key, outDir, declaration, retired, incomplete, dryRun, &extras)
			if retiredErr != nil {
				extras.refused = true
				return extras, retiredErr
			}
			if extras.refused {
				return extras, nil
			}
			if retiredSnapshot != nil {
				legacySnapshots = append(legacySnapshots, retiredSnapshot)
			}
		}
		var manifestState *portableState
		for _, supportInstall := range supportInstallers {
			if supportInstall.install == nil {
				continue
			}
			authority := nativeHookSupportAuthority{cleanSources: map[string]bool{}}
			if !supportInstall.key.machineScope {
				var sourceErr error
				authority.cleanSources, sourceErr = nativeHookCleanSupportSources(file, nativeSnapshot.raw, proof, proofErr)
				if sourceErr != nil {
					extras.refused = true
					return extras, diag.NewCodedError(diag.CodeMaterializeHookSupportConflict, diag.SourceRef{File: file.rel}, sourceErr)
				}
				if len(authority.cleanSources) > 0 {
					proofAssertion, assertionErr := nativeHookSupportProofStateAssertion(store, file.rel, proof)
					if assertionErr != nil {
						extras.refused = true
						return extras, diag.NewCodedError(diag.CodeMaterializeHookSupportConflict, diag.SourceRef{File: file.rel}, assertionErr)
					}
					authority.assertions = append(authority.assertions, nativeHookSupportSnapshotAssertion(nativeSnapshot))
					for _, snapshot := range legacySnapshots {
						authority.assertions = append(authority.assertions, nativeHookSupportSnapshotAssertion(snapshot))
					}
					authority.assertions = append(authority.assertions, proofAssertion)
				}
			}
			pending, supportState, installErr := supportInstall.install(ctx, dryRun, authority)
			if supportInstall.key == key {
				manifestState = supportState
			}
			if installErr != nil {
				extras.refused = true
				if _, coded := diag.AsCodedError(installErr); coded {
					return extras, installErr
				}
				extras.diagnostics = append(extras.diagnostics, diag.Diagnostic{
					Code: "materialize.write.error", Severity: diag.SeverityError, Target: string(key.target),
					Message: "Hook support could not be installed safely; Native publication and legacy cleanup were refused",
				})
				return extras, nil
			}
			extras.pending = extras.pending || pending
			if snapshotErr := revalidateNativeHookAggregateSnapshot(nativeSnapshot); snapshotErr != nil {
				extras.refused = true
				return extras, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: file.rel}, snapshotErr)
			}
			for _, snapshot := range legacySnapshots {
				if snapshotErr := revalidateNativeHookAggregateSnapshot(snapshot); snapshotErr != nil {
					extras.refused = true
					return extras, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: snapshot.rel}, snapshotErr)
				}
			}
		}
		if !incomplete {
			supportExtras, supportErr := nativeHookSupportCleanup(key, repoRoot, outDir, declaration, manifestState, dryRun)
			if supportErr != nil {
				extras.refused = true
				if _, coded := diag.AsCodedError(supportErr); coded {
					return extras, supportErr
				}
				if errors.Is(supportErr, dependencytxn.ErrGenerationConflict) {
					return extras, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: outDir}, supportErr)
				}
				extras.diagnostics = append(extras.diagnostics, nativeHookLegacyRefusal(key))
				return extras, nil
			}
			extras.participants = append(extras.participants, supportExtras.participants...)
			extras.assertions = append(extras.assertions, supportExtras.assertions...)
			extras.manifestCommits = append(extras.manifestCommits, supportExtras.manifestCommits...)
			extras.backups = append(extras.backups, supportExtras.backups...)
			extras.pending = extras.pending || supportExtras.pending
			extras.diagnostics = append(extras.diagnostics, supportExtras.diagnostics...)
		}
		return extras, nil
	}
}

func nativeHookMCPDiagnostic(key outputKey, err error) diag.Diagnostic {
	if coded, ok := diag.AsCodedError(err); ok {
		diagnostic := coded.Diagnostic("mcpServers")
		diagnostic.Target = string(key.target)
		return diagnostic
	}
	return diag.Diagnostic{Code: "materialize.write.error", Severity: diag.SeverityError, Target: string(key.target), Resource: "mcpServers", Message: "shared MCP container could not be reconciled safely; previous entries were retained"}
}

func combineOwnedJSONPatches(hooks, mcps ownedJSONPatch) ownedJSONPatch {
	hooks.owned = append(hooks.owned, mcps.owned...)
	hooks.collisions = append(hooks.collisions, mcps.collisions...)
	hooks.drifted = append(hooks.drifted, mcps.drifted...)
	hooks.prune = append(hooks.prune, mcps.prune...)
	hooks.prunePostponed = append(hooks.prunePostponed, mcps.prunePostponed...)
	hooks.satisfied = append(hooks.satisfied, mcps.satisfied...)
	hooks.satisfactions = append(hooks.satisfactions, mcps.satisfactions...)
	for key, raw := range mcps.writeMcp {
		hooks.writeMcp[key] = raw
	}
	hooks.deleteMcp = append(hooks.deleteMcp, mcps.deleteMcp...)
	hooks.pruneSuppressed = hooks.pruneSuppressed || mcps.pruneSuppressed
	if len(mcps.reconciledKinds) > 0 {
		if hooks.reconciledKinds == nil {
			hooks.reconciledKinds = make(map[ownership.EntryKind]bool)
		}
		for kind, reconciled := range mcps.reconciledKinds {
			hooks.reconciledKinds[kind] = reconciled
		}
	}
	return hooks
}

func nativeHookLegacyRefusal(key outputKey) diag.Diagnostic {
	return diag.Diagnostic{
		Code:     diag.CodeMaterializeHookLegacyMalformed,
		Severity: diag.SeverityError,
		Target:   string(key.target),
		Message:  "a declared legacy hook aggregate could not be reconciled safely; native and legacy files were left unchanged",
	}
}

func nativeHookRetiredRefusal(key outputKey, rel string) diag.Diagnostic {
	return diag.Diagnostic{
		Code:     diag.CodeHookNativeToleranceRefused,
		Severity: diag.SeverityError,
		Target:   string(key.target),
		Resource: rel,
		Message:  "a retired native hook aggregate could not be reconciled safely; active and retired files were left unchanged",
		Source:   diag.SourceRef{File: rel},
	}
}

func reconcileRetiredNativeHookFile(store *ownership.Store, key outputKey, outDir string, declaration nativeHookAggregateDeclaration, retired targetmeta.NativeAggregateLocation, incomplete, dryRun bool, extras *nativeHookTransactionExtras) (*nativeHookAggregateSnapshot, error) {
	retiredRel := path.Join(declaration.partition.Prefix, retired.Path)
	retiredAbs := filepath.Join(outDir, filepath.FromSlash(retiredRel))
	retiredParent := path.Dir(retiredRel)
	if retiredParent != "." {
		if _, err := validatePortableOutputDir(outDir, retiredParent); err != nil {
			extras.refused = true
			extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
			return nil, nil
		}
	}
	retiredProof, retiredProofErr := store.Proof(retiredRel)
	if retiredProofErr != nil && !errors.Is(retiredProofErr, ownership.ErrStateMissing) {
		extras.refused = true
		extras.diagnostics = append(extras.diagnostics, ownedAggregateProofDiags(key, outDir, retiredRel, retiredProofErr)...)
		extras.diagnostics = append(extras.diagnostics, nativeHookProofUnavailableDiagnostic(key, retiredRel))
		return nil, nil
	}
	retiredRaw, readErr := ownership.ReadAggregateFileAt(outDir, retiredRel)
	if errors.Is(readErr, os.ErrNotExist) {
		snapshot, snapshotErr := nativeHookAggregateSnapshotAtPlan(retiredAbs, retiredRel, nil, readErr)
		if snapshotErr != nil {
			return nil, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: retiredRel}, snapshotErr)
		}
		extras.assertions = append(extras.assertions, dependencytxn.DesiredFile{Path: retiredAbs, Expected: snapshot.generation, Delete: true})
		if !incomplete && (retiredProof.OwnedCount() > 0 || len(retiredProof.HookSatisfactions()) > 0) {
			extras.retiredMutations = append(extras.retiredMutations, ownership.Mutation{
				Rel:                   retiredRel,
				AbsFile:               retiredAbs,
				Entries:               retiredNonHookOwnedEntries(retiredProof),
				Reason:                ownership.ReasonSync,
				ExpectPriorGeneration: retiredProof.Generation(),
			})
			if extras.retiredSatisfactions == nil {
				extras.retiredSatisfactions = make(map[string][]ownership.HookSatisfaction)
			}
			extras.retiredSatisfactions[retiredRel] = []ownership.HookSatisfaction{}
			extras.pending = true
		}
		return snapshot, nil
	}
	if readErr != nil {
		extras.refused = true
		extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
		return nil, nil
	}
	retiredDoc, parseErr := jsonc.Parse(retiredRel, retiredRaw)
	if parseErr != nil {
		if !dryRun {
			_, _ = store.BackupOnly(retiredRel, retiredAbs, ownership.ReasonSync)
		}
		extras.refused = true
		if coded, ok := diag.AsCodedError(parseErr); ok && coded.Code == diag.CodeJSONDuplicateKey {
			d := coded.Diagnostic(retiredRel)
			d.Target = string(key.target)
			extras.diagnostics = append(extras.diagnostics, d)
		} else {
			extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
		}
		return nil, nil
	}
	retiredSpec := ownedJSONFileSpec{
		rel:       retiredRel,
		container: retired.Member,
		envelope:  retired.Envelope,
		hookShape: declaration.aggregate.Shape,
	}
	if envErr := validateOwnedJSONEnvelope(retiredDoc, retiredSpec, false); envErr != nil {
		extras.refused = true
		extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
		return nil, nil
	}
	container, _, containerErr := ownedJSONContainerNode(retiredDoc, retiredSpec)
	if containerErr != nil {
		extras.refused = true
		extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
		return nil, nil
	}
	snapshot, snapshotErr := nativeHookAggregateSnapshotAtPlan(retiredAbs, retiredRel, retiredRaw, nil)
	if snapshotErr != nil {
		return nil, diag.NewCodedError(diag.CodeOwnershipGenerationConflict, diag.SourceRef{File: retiredRel}, snapshotErr)
	}
	if container == nil {
		extras.assertions = append(extras.assertions, dependencytxn.DesiredFile{
			Path: retiredAbs, Expected: snapshot.generation, ExpectedMode: snapshot.mode,
			Bytes: append([]byte(nil), snapshot.raw...), Mode: snapshot.mode,
		})
		if !incomplete && (retiredProof.OwnedCount() > 0 || len(retiredProof.HookSatisfactions()) > 0) {
			extras.retiredMutations = append(extras.retiredMutations, ownership.Mutation{
				Rel:                   retiredRel,
				AbsFile:               retiredAbs,
				NextBytes:             retiredRaw,
				Entries:               retiredNonHookOwnedEntries(retiredProof),
				Reason:                ownership.ReasonSync,
				ExpectPriorGeneration: retiredProof.Generation(),
			})
			if extras.retiredSatisfactions == nil {
				extras.retiredSatisfactions = make(map[string][]ownership.HookSatisfaction)
			}
			extras.retiredSatisfactions[retiredRel] = []ownership.HookSatisfaction{}
			extras.pending = true
		}
		return snapshot, nil
	}
	existing, shapeErr := ownedJSONExistingEntries(retiredSpec, container)
	if shapeErr != nil {
		extras.refused = true
		extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
		return nil, nil
	}
	if incomplete {
		extras.assertions = append(extras.assertions, dependencytxn.DesiredFile{
			Path: retiredAbs, Expected: snapshot.generation, ExpectedMode: snapshot.mode,
			Bytes: append([]byte(nil), snapshot.raw...), Mode: snapshot.mode,
		})
		return snapshot, nil
	}
	existingValues := make([]ownership.EntryValue, 0, len(existing))
	for _, entry := range existing {
		existingValues = append(existingValues, entry.value)
	}
	drift := ownership.Classify(retiredProof, existingValues, nil)
	next, changed, deleteFile, removals, err := pruneRetiredNativeHookDocument(retiredDoc, container, retiredSpec, drift.Stale)
	if err != nil {
		extras.refused = true
		extras.diagnostics = append(extras.diagnostics, nativeHookRetiredRefusal(key, retiredRel))
		return nil, nil
	}
	remainingOwned := retiredRemainingOwnedEntries(retiredProof, drift.Stale)
	if changed {
		participant := dependencytxn.DesiredFile{Path: retiredAbs, Expected: snapshot.generation, ExpectedMode: snapshot.mode}
		var nextBytes []byte
		if deleteFile {
			participant.Delete = true
		} else {
			participant.Bytes = next
			participant.Mode = snapshot.mode
			nextBytes = next
		}
		extras.participants = append(extras.participants, participant)
		extras.backups = append(extras.backups, nativeHookBackup{rel: retiredRel, abs: retiredAbs})
		for _, removal := range removals {
			extras.hookChanges = append(extras.hookChanges, HookChange{
				Target:       key.target,
				MachineScope: key.machineScope,
				File:         retiredAbs,
				Event:        removal.event,
				Matcher:      removal.matcher,
				Before:       removal.before,
			})
		}
		extras.retiredMutations = append(extras.retiredMutations, ownership.Mutation{
			Rel:                   retiredRel,
			AbsFile:               retiredAbs,
			NextBytes:             nextBytes,
			Entries:               remainingOwned,
			Reason:                ownership.ReasonSync,
			ExpectPriorGeneration: retiredProof.Generation(),
		})
		if extras.retiredSatisfactions == nil {
			extras.retiredSatisfactions = make(map[string][]ownership.HookSatisfaction)
		}
		extras.retiredSatisfactions[retiredRel] = []ownership.HookSatisfaction{}
		extras.pending = true
	} else {
		extras.assertions = append(extras.assertions, dependencytxn.DesiredFile{
			Path: retiredAbs, Expected: snapshot.generation, ExpectedMode: snapshot.mode,
			Bytes: append([]byte(nil), snapshot.raw...), Mode: snapshot.mode,
		})
		if retiredProof.OwnedCount() > len(remainingOwned) || len(retiredProof.HookSatisfactions()) > 0 {
			extras.retiredMutations = append(extras.retiredMutations, ownership.Mutation{
				Rel:                   retiredRel,
				AbsFile:               retiredAbs,
				NextBytes:             retiredRaw,
				Entries:               remainingOwned,
				Reason:                ownership.ReasonSync,
				ExpectPriorGeneration: retiredProof.Generation(),
			})
			if extras.retiredSatisfactions == nil {
				extras.retiredSatisfactions = make(map[string][]ownership.HookSatisfaction)
			}
			extras.retiredSatisfactions[retiredRel] = []ownership.HookSatisfaction{}
			extras.pending = true
		}
	}
	return snapshot, nil
}

func retiredNonHookOwnedEntries(proof ownership.Proof) []ownership.Entry {
	var retained []ownership.Entry
	for _, id := range proof.OwnedIDs() {
		if id.Kind == ownership.KindHook {
			continue
		}
		if entry, ok := proof.Entry(id); ok {
			retained = append(retained, entry)
		}
	}
	return retained
}

func retiredRemainingOwnedEntries(proof ownership.Proof, pruned []ownership.EntryID) []ownership.Entry {
	prunedSet := make(map[ownership.EntryID]bool, len(pruned))
	for _, id := range pruned {
		prunedSet[id] = true
	}
	var retained []ownership.Entry
	for _, id := range proof.OwnedIDs() {
		if prunedSet[id] {
			continue
		}
		if id.Kind == ownership.KindHook {
			continue
		}
		if entry, ok := proof.Entry(id); ok {
			retained = append(retained, entry)
		}
	}
	return retained
}

func pruneRetiredNativeHookDocument(doc *jsonc.Document, container *jsonc.Node, file ownedJSONFileSpec, pruneIDs []ownership.EntryID) ([]byte, bool, bool, []nativeHookLegacyRemoval, error) {
	if len(pruneIDs) == 0 {
		return doc.Bytes(), false, false, nil, nil
	}
	pruneSet := make(map[ownership.EntryID]bool, len(pruneIDs))
	for _, id := range pruneIDs {
		if id.Kind == ownership.KindHook {
			pruneSet[id] = true
		}
	}
	if len(pruneSet) == 0 {
		return doc.Bytes(), false, false, nil, nil
	}
	changed := false
	var removals []nativeHookLegacyRemoval
	for _, event := range container.Keys() {
		eventNode, ok := container.Member(event)
		if !ok || eventNode.Kind() != jsonc.KindArray {
			continue
		}
		var retained [][]byte
		eventChanged := false
		for i := 0; i < eventNode.Len(); i++ {
			element, _ := eventNode.Element(i)
			canonical, err := jsonc.Canonicalize(file.rel, element.Raw())
			if err != nil {
				return nil, false, false, nil, err
			}
			normalized, err := canonicalOwnedJSON(canonical)
			if err != nil {
				return nil, false, false, nil, err
			}
			identity, err := ownedJSONHookIdentity(event, normalized)
			if err != nil {
				return nil, false, false, nil, err
			}
			id := ownership.EntryID{Kind: ownership.KindHook, Container: event, IdentityDigest: identity}
			if pruneSet[id] {
				removals = append(removals, nativeHookLegacyRemoval{event: event, matcher: hookReviewMatcher(normalized), before: normalized})
				eventChanged = true
				changed = true
				continue
			}
			retained = append(retained, element.Raw())
		}
		if eventChanged {
			if len(retained) == 0 {
				doc.DeleteMember(container, event)
			} else {
				doc.SetElements(eventNode, retained)
			}
		}
	}
	if !changed {
		return doc.Bytes(), false, false, nil, nil
	}
	root := doc.Root()
	if file.container != "" && len(container.Keys()) == 0 {
		doc.DeleteMember(root, file.container)
	}
	if len(root.Keys()) == 0 {
		return nil, true, true, removals, nil
	}
	return doc.Bytes(), doc.Changed(), false, removals, nil
}

func nativeHookLegacyBoundaryAffected(key outputKey, repoRoot, failedPath string, work *ownedJSONAggregateWork) bool {
	if failedPath == "" || work == nil {
		return false
	}
	boundSource := false
	for _, entry := range work.entries {
		if entry.kind == ownership.KindHook && (entry.sourceDigest != "" || len(entry.sourceEvidence) > 0) {
			boundSource = true
			break
		}
	}
	if !boundSource {
		return false
	}
	destination, _, err := nativeHookJSONLayout(key, repoRoot)
	if err != nil {
		return false
	}
	declaration, err := nativeHookAggregateForScope(targetmeta.Target(key.target), key.machineScope)
	if err != nil || len(declaration.file.Legacy) == 0 {
		return false
	}
	var declaredPaths []string
	for _, legacy := range declaration.file.Legacy {
		declaredPaths = append(declaredPaths, filepath.Join(destination.Root, filepath.FromSlash(path.Join(declaration.partition.Prefix, legacy))))
	}
	for _, supportDir := range nativeHookLegacySupportDirs(key, declaration) {
		declaredPaths = append(declaredPaths, filepath.Join(destination.Root, filepath.FromSlash(supportDir)))
	}
	for _, declaredPath := range declaredPaths {
		if nativeHookPathsOverlap(failedPath, declaredPath) {
			return true
		}
	}
	return false
}

func nativeHookPathsOverlap(left, right string) bool {
	left, leftErr := filepath.Abs(filepath.Clean(left))
	right, rightErr := filepath.Abs(filepath.Clean(right))
	if leftErr != nil || rightErr != nil {
		return false
	}
	contains := func(root, candidate string) bool {
		rel, err := filepath.Rel(root, candidate)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
	}
	return contains(left, right) || contains(right, left)
}

func nativeHookLegacySupportDirs(key outputKey, declaration nativeHookAggregateDeclaration) []string {
	info, ok := harness.TargetInfoFor(key.target)
	if !ok {
		return nil
	}
	preserved := info.PreservedLegacyDirs.Project
	if key.machineScope {
		preserved = info.PreservedLegacyDirs.User
	}
	seen := make(map[string]bool)
	var dirs []string
	for _, legacy := range declaration.file.Legacy {
		parent := path.Clean(path.Dir(path.Join(declaration.partition.Prefix, legacy)))
		if parent == "." {
			continue
		}
		var narrower, exact []string
		for _, candidate := range preserved {
			candidate = path.Clean(candidate)
			if candidate == parent {
				exact = append(exact, candidate)
			} else if slashPathWithin(parent, candidate) {
				narrower = append(narrower, candidate)
			}
		}
		selected := narrower
		if len(selected) == 0 {
			selected = exact
		}
		if len(selected) == 0 && parent != "." {
			selected = []string{parent}
		}
		for _, dir := range selected {
			if info.PreservesLegacyPath(dir, key.machineScope) {
				continue
			}
			if !seen[dir] {
				seen[dir] = true
				dirs = append(dirs, dir)
			}
		}
	}
	sort.Strings(dirs)
	return dirs
}

func slashPathWithin(parent, child string) bool {
	parent = path.Clean(parent)
	child = path.Clean(child)
	if parent == "." {
		return child != "." && !path.IsAbs(child)
	}
	return strings.HasPrefix(child, strings.TrimSuffix(parent, "/")+"/")
}

func nativeHookPortableProtectedPaths(key outputKey, repoRoot, outDir string) map[string]bool {
	protected := make(map[string]bool)
	destination, file, err := nativeHookJSONLayout(key, repoRoot)
	if err != nil {
		return protected
	}
	root, rootErr := ownership.CanonicalRoot(outDir)
	if rootErr != nil {
		return protected
	}
	destinationRoot, destinationErr := ownership.CanonicalRoot(destination.Root)
	if destinationErr != nil {
		return protected
	}
	add := func(rel string, directory bool) {
		if rel == "" || rel == "." {
			return
		}
		abs := filepath.Join(destinationRoot, filepath.FromSlash(rel))
		pathRel, err := filepath.Rel(root, abs)
		if err != nil || pathRel == "." || pathRel == ".." || strings.HasPrefix(pathRel, ".."+string(filepath.Separator)) || filepath.IsAbs(pathRel) {
			return
		}
		protectedRel := filepath.ToSlash(pathRel)
		if directory {
			protectedRel += "/"
		}
		protected[protectedRel] = true
	}
	add(file.rel, false)
	declaration, err := nativeHookAggregateForScope(targetmeta.Target(key.target), key.machineScope)
	if err != nil {
		return protected
	}
	for _, legacy := range declaration.file.Legacy {
		add(path.Join(declaration.partition.Prefix, legacy), false)
	}
	for _, retired := range declaration.file.RetiredNative {
		add(path.Join(declaration.partition.Prefix, retired.Path), false)
	}
	for _, forward := range declaration.file.ForwardNative {
		add(path.Join(declaration.partition.Prefix, forward.Path), false)
	}
	for _, supportDir := range nativeHookLegacySupportDirs(key, declaration) {
		add(supportDir, true)
	}
	return protected
}

func nativeHookExcludedSupportFiles(key outputKey) map[string]bool {
	excluded := make(map[string]bool)
	if layout, ok := targetmeta.LookupNativeLayout(targetmeta.Target(key.target)); ok {
		for _, partition := range layout.Partitions {
			for _, aggregate := range partition.Aggregates {
				file := aggregate.Project
				if key.machineScope {
					file = aggregate.User
				}
				if file.Path != "" {
					excluded[path.Join(partition.Prefix, file.Path)] = true
				}
				for _, legacy := range file.Legacy {
					excluded[path.Join(partition.Prefix, legacy)] = true
				}
				for _, retired := range file.RetiredNative {
					excluded[path.Join(partition.Prefix, retired.Path)] = true
				}
				for _, forward := range file.ForwardNative {
					excluded[path.Join(partition.Prefix, forward.Path)] = true
				}
			}
		}
	}
	if info, ok := harness.TargetInfoFor(key.target); ok {
		for _, rel := range info.AggregateFilesForScope(key.machineScope) {
			excluded[path.Clean(rel)] = true
		}
	}
	return excluded
}

type nativeHookLegacyRemoval struct {
	event   string
	matcher string
	before  json.RawMessage
}

func nativeHookLegacyPatch(doc *jsonc.Document, member string, expectedEvents map[string]bool) ([]byte, bool, bool, []nativeHookLegacyRemoval, error) {
	root := doc.Root()
	if root.Kind() != jsonc.KindObject {
		return nil, false, false, nil, fmt.Errorf("legacy hook root is not an object")
	}
	container := root
	if member != "" {
		var ok bool
		container, ok = root.Member(member)
		if !ok {
			return doc.Bytes(), false, false, nil, nil
		}
		if container.Kind() != jsonc.KindObject {
			return nil, false, false, nil, fmt.Errorf("legacy hook envelope is not an object")
		}
	}
	changed := false
	var removals []nativeHookLegacyRemoval
	for _, event := range container.Keys() {
		eventNode, ok := container.Member(event)
		if !ok {
			continue
		}
		if eventNode.Kind() != jsonc.KindArray {
			if member == "" && !expectedEvents[event] {
				continue
			}
			return nil, false, false, nil, fmt.Errorf("legacy hook event is not an array")
		}
		var elements [][]byte
		eventChanged := false
		for i := 0; i < eventNode.Len(); i++ {
			entry, _ := eventNode.Element(i)
			if entry.Kind() != jsonc.KindObject {
				return nil, false, false, nil, fmt.Errorf("legacy hook entry is not an object")
			}
			if isManagedNode(entry) {
				canonical, err := canonicalOwnedJSON(entry.Raw())
				if err != nil {
					return nil, false, false, nil, fmt.Errorf("legacy hook entry cannot be canonicalized")
				}
				removals = append(removals, nativeHookLegacyRemoval{event: event, matcher: hookReviewMatcher(canonical), before: canonical})
				eventChanged = true
				changed = true
				continue
			}
			if handlers, hasHandlers := entry.Member("hooks"); hasHandlers {
				if handlers.Kind() != jsonc.KindArray {
					return nil, false, false, nil, fmt.Errorf("legacy hook group handlers are not an array")
				}
				var retained [][]byte
				var removed []json.RawMessage
				handlersChanged := false
				for j := 0; j < handlers.Len(); j++ {
					handler, _ := handlers.Element(j)
					if handler.Kind() != jsonc.KindObject {
						return nil, false, false, nil, fmt.Errorf("legacy hook handler is not an object")
					}
					if isManagedNode(handler) {
						canonical, err := canonicalOwnedJSON(handler.Raw())
						if err != nil {
							return nil, false, false, nil, fmt.Errorf("legacy hook handler cannot be canonicalized")
						}
						removed = append(removed, canonical)
						handlersChanged = true
						continue
					}
					retained = append(retained, handler.Raw())
				}
				if handlersChanged {
					removedRaw, err := json.Marshal(removed)
					if err != nil {
						return nil, false, false, nil, fmt.Errorf("legacy hook removal cannot be encoded")
					}
					parts := map[string]json.RawMessage{"hooks": removedRaw}
					if matcherNode, hasMatcher := entry.Member("matcher"); hasMatcher {
						parts["matcher"] = matcherNode.Raw()
					}
					groupRaw, err := json.Marshal(parts)
					if err != nil {
						return nil, false, false, nil, fmt.Errorf("legacy hook removal cannot be encoded")
					}
					canonical, err := canonicalOwnedJSON(groupRaw)
					if err != nil {
						return nil, false, false, nil, fmt.Errorf("legacy hook removal cannot be canonicalized")
					}
					removals = append(removals, nativeHookLegacyRemoval{event: event, matcher: hookReviewMatcher(canonical), before: canonical})
					doc.SetElements(handlers, retained)
					eventChanged = true
					changed = true
				}
			}
			elements = append(elements, entry.Raw())
		}
		if eventChanged {
			if len(elements) == 0 {
				doc.DeleteMember(container, event)
			} else {
				doc.SetElements(eventNode, elements)
			}
		}
	}
	if changed && member != "" && len(container.Keys()) == 0 {
		doc.DeleteMember(root, member)
	}
	if changed && len(root.Keys()) == 0 {
		return nil, true, true, removals, nil
	}
	return doc.Bytes(), doc.Changed(), false, removals, nil
}

func nativeHookPortableManifestPath(repoRoot string, machineScope bool) (string, error) {
	manifestPath, err := portableManifestPath(repoRoot, machineScope)
	if err != nil {
		return repoRoot, err
	}
	root := repoRoot
	if machineScope {
		root, err = os.UserHomeDir()
		if err != nil {
			return manifestPath, err
		}
	}
	rel, err := filepath.Rel(root, manifestPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return manifestPath, fmt.Errorf("portable manifest path is outside its authorized root")
	}
	parent := filepath.ToSlash(filepath.Dir(rel))
	if parent != "." {
		if _, err := validatePortableOutputDir(root, parent); err != nil {
			return manifestPath, err
		}
	}
	info, err := os.Lstat(manifestPath)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return manifestPath, fmt.Errorf("portable manifest is not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return manifestPath, err
	}
	return manifestPath, nil
}

func nativeHookSupportCleanup(key outputKey, repoRoot, outDir string, declaration nativeHookAggregateDeclaration, state *portableState, dryRun bool) (extras nativeHookTransactionExtras, retErr error) {
	extras = nativeHookTransactionExtras{}
	supportDirs := nativeHookLegacySupportDirs(key, declaration)
	if len(supportDirs) == 0 {
		return extras, nil
	}
	manifestPath, err := nativeHookPortableManifestPath(repoRoot, key.machineScope)
	if err != nil {
		return extras, portableManifestError(manifestPath, err)
	}
	if state == nil {
		state, err = loadNativeHookSupportState(repoRoot, key.machineScope)
		if err != nil {
			return extras, portableManifestError(manifestPath, err)
		}
	}
	manifestBytes, manifestGeneration, manifestMode, snapshotErr := dependencytxn.ReadSnapshot(state.path)
	if snapshotErr != nil {
		return extras, portableManifestError(state.path, snapshotErr)
	}
	if err := validatePortableManifestSnapshot(state, manifestBytes, manifestGeneration, manifestMode); err != nil {
		return extras, portableManifestError(state.path, err)
	}
	nextState := *state
	nextState.entries = make(map[string]portableManifestEntry, len(state.entries))
	for key, entry := range state.entries {
		nextState.entries[key] = entry
	}
	excluded := nativeHookExcludedSupportFiles(key)
	var removals []dependencytxn.DesiredFile
	removedManifest := false
	for _, supportDir := range supportDirs {
		dirAbs, err := validatePortableOutputDir(outDir, supportDir)
		if err != nil {
			return nativeHookTransactionExtras{}, err
		}
		dirInfo, err := os.Lstat(dirAbs)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nativeHookTransactionExtras{}, err
		}
		if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
			return nativeHookTransactionExtras{}, fmt.Errorf("legacy support component is not a real directory")
		}
		walkErr := filepath.WalkDir(dirAbs, func(candidate string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if candidate == dirAbs || entry.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(outDir, candidate)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if excluded[rel] {
				return nil
			}
			info, err := os.Lstat(candidate)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				linkTarget, generation, err := dependencytxn.ReadSymlinkSnapshot(candidate)
				if err != nil {
					return fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, candidate)
				}
				if !nativeHookCacheLinkContained(candidate, linkTarget) {
					return nil
				}
				removals = append(removals, dependencytxn.DesiredFile{
					Path: candidate, Expected: generation, ExpectedLinkTarget: linkTarget, Delete: true,
				})
				if manifestEntry, ok := state.entries[portableManifestKey(key.target, rel)]; ok && manifestEntry.Digest != "" &&
					nativeHookSymlinkSnapshotDigest(info.Mode(), linkTarget) == manifestEntry.Digest {
					nextState.remove(key.target, rel)
					removedManifest = true
				}
				return nil
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			manifestEntry, ok := state.entries[portableManifestKey(key.target, rel)]
			if !ok || manifestEntry.Digest == "" {
				return nil
			}
			data, generation, mode, err := dependencytxn.ReadSnapshot(candidate)
			if err != nil {
				return fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, candidate)
			}
			if nativeHookRegularSnapshotDigest(data, mode) != manifestEntry.Digest {
				return nil
			}
			removals = append(removals, dependencytxn.DesiredFile{
				Path: candidate, Expected: generation, ExpectedMode: mode, Delete: true,
			})
			nextState.remove(key.target, rel)
			removedManifest = true
			return nil
		})
		if walkErr != nil {
			return nativeHookTransactionExtras{}, walkErr
		}
	}
	if len(removals) == 0 {
		return extras, nil
	}
	extras.participants = append(extras.participants, removals...)
	extras.pending = true
	if dryRun {
		if err := appendNativeHookCleanupManifestPlan(&extras, state, nextState, manifestBytes, manifestGeneration, manifestMode, removedManifest, nil, false); err != nil {
			return nativeHookTransactionExtras{}, err
		}
		return extras, nil
	}
	manifestParent, err := state.captureManifestParent(true)
	if err != nil {
		return nativeHookTransactionExtras{}, portableManifestError(state.path, err)
	}
	manifestNamespace, namespaceErr := state.manifestNamespaceExpectation(manifestParent)
	parentCloseErr := manifestParent.Close()
	if namespaceErr != nil || parentCloseErr != nil {
		return nativeHookTransactionExtras{}, portableManifestError(state.path, errors.Join(namespaceErr, parentCloseErr))
	}
	if err := appendNativeHookCleanupManifestPlan(&extras, state, nextState, manifestBytes, manifestGeneration, manifestMode, removedManifest, manifestNamespace, true); err != nil {
		return nativeHookTransactionExtras{}, err
	}
	return extras, nil
}

func appendNativeHookCleanupManifestPlan(extras *nativeHookTransactionExtras, state *portableState, nextState portableState, manifestBytes []byte, manifestGeneration dependencytxn.Generation, manifestMode fs.FileMode, removedManifest bool, namespace *dependencytxn.NamespaceExpectation, recordCommit bool) error {
	if recordCommit && namespace == nil {
		return fmt.Errorf("%w: manifest commit plan has no captured namespace", dependencytxn.ErrGenerationConflict)
	}
	appendReceipt := func(participant dependencytxn.DesiredFile) {
		if recordCommit {
			extras.manifestCommits = append(extras.manifestCommits, nativeHookManifestCommit{state: state, participant: participant})
		}
	}
	appendAssertion := func() {
		participant := portableManifestAssertion(state.path, manifestBytes, manifestGeneration, manifestMode, namespace)
		extras.assertions = append(extras.assertions, participant)
		appendReceipt(participant)
	}
	if removedManifest {
		manifestNext, hasEntries, err := nextState.serialized()
		if err != nil {
			return err
		}
		if hasEntries && !bytes.Equal(manifestBytes, manifestNext) {
			participant := dependencytxn.DesiredFile{
				Path: state.path, Expected: manifestGeneration, ExpectedMode: manifestMode, Namespace: namespace,
				Bytes: manifestNext, Mode: manifestMode,
			}
			extras.participants = append(extras.participants, participant)
			appendReceipt(participant)
		} else if !hasEntries && manifestGeneration.Exists {
			participant := dependencytxn.DesiredFile{
				Path: state.path, Expected: manifestGeneration, ExpectedMode: manifestMode, Namespace: namespace, Delete: true,
			}
			extras.participants = append(extras.participants, participant)
			appendReceipt(participant)
		} else {
			appendAssertion()
		}
	} else {
		appendAssertion()
	}
	return nil
}

func validatePortableManifestSnapshot(state *portableState, data []byte, generation dependencytxn.Generation, mode fs.FileMode) error {
	if state.exists != generation.Exists || !bytes.Equal(state.raw, data) || (state.exists && state.mode.Perm() != mode.Perm()) {
		return fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, state.path)
	}
	current, err := readPortableManifestSnapshot(state.path)
	if err != nil {
		return err
	}
	if !portableManifestSnapshotMatches(state.pin, current) {
		return fmt.Errorf("%w: %s", dependencytxn.ErrGenerationConflict, state.path)
	}
	return nil
}

func portableManifestError(path string, err error) error {
	code := "materialize.manifest.error"
	if errors.Is(err, dependencytxn.ErrGenerationConflict) {
		code = diag.CodeOwnershipGenerationConflict
	}
	return diag.NewCodedError(code, diag.SourceRef{File: path}, err)
}

func portableManifestAssertion(path string, data []byte, generation dependencytxn.Generation, mode fs.FileMode, namespace *dependencytxn.NamespaceExpectation) dependencytxn.DesiredFile {
	assertion := dependencytxn.DesiredFile{Path: path, Expected: generation, Namespace: namespace}
	if generation.Exists {
		assertion.ExpectedMode = mode
		assertion.Bytes = data
		assertion.Mode = mode
	} else {
		assertion.Delete = true
	}
	return assertion
}

func nativeHookCacheLinkContained(link, target string) bool {
	cacheRoot, err := filepath.Abs(cache.CacheDir())
	if err != nil {
		return false
	}
	cacheRoot, err = filepath.EvalSymlinks(cacheRoot)
	if err != nil {
		return false
	}
	targetPath := target
	if !filepath.IsAbs(targetPath) {
		targetPath = filepath.Join(filepath.Dir(link), targetPath)
	}
	targetPath, err = filepath.Abs(targetPath)
	if err != nil {
		return false
	}
	resolvedTarget, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return false
	}
	inside, err := portablePathWithinRoot(cacheRoot, resolvedTarget)
	if err != nil || !inside {
		return false
	}
	info, err := os.Stat(resolvedTarget)
	return err == nil && info.Mode().IsRegular()
}

func nativeHookRegularSnapshotDigest(data []byte, mode fs.FileMode) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "file\x00\x00%#o\x00%d\x00", mode.Perm(), len(data))
	_, _ = h.Write(data)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func nativeHookSymlinkSnapshotDigest(mode fs.FileMode, target string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "symlink\x00\x00%#o\x00%d\x00%s", mode.Perm(), len(target), target)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func nativeHookPruneFencePaths(target hcc.Target, machineScope bool) []string {
	key := outputKey{target: target, machineScope: machineScope}
	declaration, err := nativeHookAggregateForScope(targetmeta.Target(target), machineScope)
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var paths []string
	add := func(rel string, directory bool) {
		rel = path.Clean(rel)
		if rel == "" || rel == "." {
			return
		}
		if directory {
			rel += "/"
		}
		if seen[rel] {
			return
		}
		seen[rel] = true
		paths = append(paths, rel)
	}
	add(path.Join(declaration.partition.Prefix, declaration.file.Path), false)
	for _, legacy := range declaration.file.Legacy {
		add(path.Join(declaration.partition.Prefix, legacy), false)
	}
	for _, dir := range nativeHookLegacySupportDirs(key, declaration) {
		add(dir, true)
	}
	sort.Strings(paths)
	return paths
}
