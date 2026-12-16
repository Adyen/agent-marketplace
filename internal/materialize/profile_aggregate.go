package materialize

import (
	"bytes"
	"slices"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
)

type ProfileAggregatePackage struct {
	ID            string
	Kind          string
	ProfileDigest string
	Files         []targetprofile.PackageFile
}

type ProfileAggregateDocument struct {
	Bytes  []byte
	Exists bool
}

type ProfileAggregatePlan struct {
	Writes             map[string][]byte
	Entries            []ownership.ProfileEntry
	CededEntries       []string
	RemovedEntries     map[string][]string
	Tombstones         []ownership.CededProfileEntry
	Refused            map[string][]string
	RefusedPaths       map[string][]string
	KeysWarning        bool
	KeysWarningEmitted bool
}

type profileAggregateClaim struct {
	packageID string
	profile   string
	container string
	key       string
	value     []byte
	digest    string
	onEdit    string
}

func PlanProfileAggregates(
	profile targetprofile.Profile,
	packages []ProfileAggregatePackage,
	prior []ownership.ProfileEntry,
	tombstones []ownership.CededProfileEntry,
	documents map[string]ProfileAggregateDocument,
	removed map[string]struct{},
	keysWarning bool,
) (ProfileAggregatePlan, error) {
	plan := ProfileAggregatePlan{
		Writes: make(map[string][]byte), Refused: make(map[string][]string),
		RefusedPaths: make(map[string][]string), RemovedEntries: make(map[string][]string),
		Entries:     make([]ownership.ProfileEntry, 0),
		KeysWarning: keysWarning,
	}
	refuse := func(id, file, reason string) {
		plan.Refused[id] = append(plan.Refused[id], reason)
		plan.RefusedPaths[id] = append(plan.RefusedPaths[id], file)
	}
	for _, tombstone := range tombstones {
		if _, removing := removed[tombstone.PackageID]; !removing {
			plan.Tombstones = append(plan.Tombstones, tombstone)
		}
	}
	packages = append([]ProfileAggregatePackage(nil), packages...)
	sort.Slice(packages, func(i, j int) bool { return packages[i].ID < packages[j].ID })
	claims := make(map[string]profileAggregateClaim)
	conflicts := make(map[string]map[string]struct{})
	for _, pkg := range packages {
		files := append([]targetprofile.PackageFile(nil), pkg.Files...)
		sort.Slice(files, func(i, j int) bool {
			left := files[i].Aggregate + "\x00" + files[i].SourcePath + "\x00" + files[i].DestinationPath
			right := files[j].Aggregate + "\x00" + files[j].SourcePath + "\x00" + files[j].DestinationPath
			return left < right
		})
		for _, file := range files {
			if file.Aggregate == "" {
				continue
			}
			declaration := profile.Aggregates[file.Aggregate]
			entries, err := targetprofile.DecodeAggregateFragment(profile, pkg.Kind, file.Aggregate, file.Bytes)
			if err != nil {
				return ProfileAggregatePlan{}, err
			}
			for _, entry := range entries {
				key := aggregateClaimKey(declaration.File, entry.Container, entry.Key)
				claim := profileAggregateClaim{
					packageID: pkg.ID, profile: pkg.ProfileDigest, container: entry.Container,
					key: entry.Key, value: entry.Value, digest: ownership.Digest(entry.Value),
					onEdit: declaration.OnEdit,
				}
				if priorClaim, ok := claims[key]; ok && priorClaim.packageID != pkg.ID {
					if conflicts[key] == nil {
						conflicts[key] = map[string]struct{}{}
					}
					conflicts[key][priorClaim.packageID] = struct{}{}
					conflicts[key][pkg.ID] = struct{}{}
				} else {
					claims[key] = claim
				}
			}
		}
	}
	conflictKeys := make([]string, 0, len(conflicts))
	for key := range conflicts {
		conflictKeys = append(conflictKeys, key)
	}
	sort.Strings(conflictKeys)
	for _, key := range conflictKeys {
		ids := conflicts[key]
		orderedIDs := make([]string, 0, len(ids))
		for id := range ids {
			orderedIDs = append(orderedIDs, id)
		}
		sort.Strings(orderedIDs)
		for _, id := range orderedIDs {
			refuse(id, aggregateClaimFile(key), "aggregate key is claimed by another selected package")
		}
	}

	priorByKey := make(map[string]ownership.ProfileEntry, len(prior))
	prior = append([]ownership.ProfileEntry(nil), prior...)
	sort.Slice(prior, func(i, j int) bool {
		left, right := prior[i], prior[j]
		leftKey := aggregateClaimKey(left.File, left.Entry.Container, left.Entry.Key)
		rightKey := aggregateClaimKey(right.File, right.Entry.Container, right.Entry.Key)
		if leftKey != rightKey {
			return leftKey < rightKey
		}
		return left.Entry.Resource < right.Entry.Resource
	})
	for _, entry := range prior {
		priorByKey[aggregateClaimKey(entry.File, entry.Entry.Container, entry.Entry.Key)] = entry
	}
	tombstoneSet := make(map[string]struct{}, len(plan.Tombstones))
	for _, tombstone := range plan.Tombstones {
		tombstoneSet[aggregateClaimKey(tombstone.File, tombstone.Container, tombstone.Key)+"\x00"+tombstone.PackageID] = struct{}{}
	}
	pkgByID := make(map[string]ProfileAggregatePackage, len(packages))
	for _, pkg := range packages {
		pkgByID[pkg.ID] = pkg
	}
	fileNames := make(map[string]struct{})
	for file := range documents {
		fileNames[file] = struct{}{}
	}
	for key := range claims {
		fileNames[aggregateClaimFile(key)] = struct{}{}
	}
	for _, entry := range prior {
		fileNames[entry.File] = struct{}{}
	}
	orderedFiles := make([]string, 0, len(fileNames))
	for file := range fileNames {
		orderedFiles = append(orderedFiles, file)
	}
	sort.Strings(orderedFiles)

	orderedClaimKeys := make([]string, 0, len(claims))
	for key := range claims {
		orderedClaimKeys = append(orderedClaimKeys, key)
	}
	sort.Strings(orderedClaimKeys)
	orderedPriorKeys := make([]string, 0, len(priorByKey))
	for key := range priorByKey {
		orderedPriorKeys = append(orderedPriorKeys, key)
	}
	sort.Strings(orderedPriorKeys)
	type aggregateDocument struct {
		document *jsonc.Document
		current  map[string][]byte
	}
	parsed := make(map[string]aggregateDocument, len(orderedFiles))
	for _, file := range orderedFiles {
		docState, hasDocument := documents[file]
		raw := docState.Bytes
		if !hasDocument || !docState.Exists {
			raw = []byte("{}\n")
		}
		doc, err := jsonc.Parse(file, raw)
		if err != nil || doc.Root().Kind() != jsonc.KindObject {
			for _, key := range orderedClaimKeys {
				claim := claims[key]
				if aggregateClaimFile(key) == file {
					refuse(claim.packageID, file, "aggregate file is malformed")
				}
			}
			for _, key := range orderedPriorKeys {
				priorEntry := priorByKey[key]
				if priorEntry.File == file {
					refuse(priorEntry.Entry.Resource, file, "aggregate file is malformed")
				}
			}
			continue
		}
		current := aggregateDocumentEntries(doc, file)
		for _, key := range orderedClaimKeys {
			claim := claims[key]
			if aggregateClaimFile(key) != file {
				continue
			}
			if _, refused := plan.Refused[claim.packageID]; refused {
				continue
			}
			if container, exists := doc.Root().Member(claim.container); exists && container.Kind() != jsonc.KindObject {
				refuse(claim.packageID, file, "aggregate container is not an object")
				continue
			}
			if _, ceded := tombstoneSet[key+"\x00"+claim.packageID]; ceded {
				continue
			}
			priorEntry, owned := priorByKey[key]
			proven := owned && priorEntry.Entry.Resource == claim.packageID &&
				priorEntry.Entry.ProfileDigest == claim.profile
			if _, present := current[key]; present && !proven {
				refuse(claim.packageID, file, "aggregate key collides with an unmanaged entry")
			}
		}
		parsed[file] = aggregateDocument{document: doc, current: current}
	}

	for _, file := range orderedFiles {
		parsedDocument, exists := parsed[file]
		if !exists {
			continue
		}
		doc := parsedDocument.document
		changed := false
		current := parsedDocument.current
		orderedFileClaims := make([]string, 0)
		for _, key := range orderedClaimKeys {
			if aggregateClaimFile(key) == file {
				orderedFileClaims = append(orderedFileClaims, key)
			}
		}
		handled := make(map[string]struct{}, len(orderedFileClaims))
		for _, key := range orderedFileClaims {
			claim := claims[key]
			if _, refused := plan.Refused[claim.packageID]; refused {
				continue
			}
			if _, gone := removed[claim.packageID]; gone {
				continue
			}
			if _, ceded := tombstoneSet[key+"\x00"+claim.packageID]; ceded {
				continue
			}
			priorEntry, owned := priorByKey[key]
			currentValue, present := current[key]
			proven := owned && priorEntry.Entry.Resource == claim.packageID &&
				priorEntry.Entry.ProfileDigest == claim.profile
			if present && (!proven || priorEntry.Entry.ValueDigest != ownership.Digest(currentValue)) {
				if proven && claim.onEdit == "cede" {
					plan.Tombstones = appendCededProfileEntry(plan.Tombstones, ownership.CededProfileEntry{
						PackageID: claim.packageID, File: file, Container: claim.container, Key: claim.key,
					})
					plan.CededEntries = append(plan.CededEntries, profileEntryPath(file, claim.container, claim.key))
					handled[key] = struct{}{}
					continue
				}
				if !proven {
					refuse(claim.packageID, file, "aggregate key collides with an unmanaged entry")
					continue
				}
			}
			if !present && proven && claim.onEdit == "cede" {
				plan.Tombstones = appendCededProfileEntry(plan.Tombstones, ownership.CededProfileEntry{
					PackageID: claim.packageID, File: file, Container: claim.container, Key: claim.key,
				})
				plan.CededEntries = append(plan.CededEntries, profileEntryPath(file, claim.container, claim.key))
				handled[key] = struct{}{}
				continue
			}
			if !present || !bytes.Equal(currentValue, claim.value) {
				var didChange bool
				doc, didChange = setAggregateDocumentEntry(doc, claim.container, claim.key, claim.value)
				if didChange {
					changed = true
				}
			}
			plan.Entries = append(plan.Entries, profileOwnershipEntry(file, claim))
			handled[key] = struct{}{}
		}
		for _, key := range orderedPriorKeys {
			priorEntry := priorByKey[key]
			if aggregateClaimFile(key) != file {
				continue
			}
			if _, reconciled := handled[key]; reconciled {
				continue
			}
			if _, refused := plan.Refused[priorEntry.Entry.Resource]; refused {
				plan.Entries = append(plan.Entries, priorEntry)
				continue
			}
			if _, removing := removed[priorEntry.Entry.Resource]; removing {
				if presentValue, exists := current[key]; exists && ownership.Digest(presentValue) == priorEntry.Entry.ValueDigest {
					if deleteAggregateDocumentEntry(doc, priorEntry.Entry.Container, priorEntry.Entry.Key) {
						changed = true
						plan.RemovedEntries[file] = append(plan.RemovedEntries[file],
							profileEntryPath(file, priorEntry.Entry.Container, priorEntry.Entry.Key))
					}
				} else if exists {
					plan.CededEntries = append(plan.CededEntries,
						profileEntryPath(file, priorEntry.Entry.Container, priorEntry.Entry.Key))
				}
				continue
			}
			selected, packageSelected := pkgByID[priorEntry.Entry.Resource]
			if !packageSelected || selected.ProfileDigest != priorEntry.Entry.ProfileDigest {
				plan.Entries = append(plan.Entries, priorEntry)
				continue
			}
			presentValue, exists := current[key]
			if exists && ownership.Digest(presentValue) == priorEntry.Entry.ValueDigest {
				if deleteAggregateDocumentEntry(doc, priorEntry.Entry.Container, priorEntry.Entry.Key) {
					changed = true
				}
				continue
			}
			if profile.Aggregates[profileAggregateName(profile, file)].OnEdit == "cede" {
				plan.Tombstones = appendCededProfileEntry(plan.Tombstones, ownership.CededProfileEntry{
					PackageID: priorEntry.Entry.Resource, File: file,
					Container: priorEntry.Entry.Container, Key: priorEntry.Entry.Key,
				})
				plan.CededEntries = append(plan.CededEntries,
					profileEntryPath(file, priorEntry.Entry.Container, priorEntry.Entry.Key))
			} else if exists {
				plan.CededEntries = append(plan.CededEntries,
					profileEntryPath(file, priorEntry.Entry.Container, priorEntry.Entry.Key))
			}
		}
		finalBytes := doc.Bytes()
		if changed {
			plan.Writes[file] = finalBytes
			if profile.ID == "herdr-app" && file == profile.Aggregates["keys"].File && !plan.KeysWarning {
				plan.KeysWarning = true
				plan.KeysWarningEmitted = true
			}
		}
		for i := range plan.Entries {
			if plan.Entries[i].File == file {
				plan.Entries[i].ContentDigest = ownership.Digest(finalBytes)
			}
		}
	}
	for _, entry := range prior {
		if _, removing := removed[entry.Entry.Resource]; removing {
			continue
		}
		key := aggregateClaimKey(entry.File, entry.Entry.Container, entry.Entry.Key)
		if hasProfileOwnership(plan.Entries, key) {
			continue
		}
		tombstoned := false
		for _, tombstone := range plan.Tombstones {
			if aggregateClaimKey(tombstone.File, tombstone.Container, tombstone.Key) == key &&
				tombstone.PackageID == entry.Entry.Resource {
				tombstoned = true
				break
			}
		}
		if tombstoned {
			continue
		}
		if _, refused := plan.Refused[entry.Entry.Resource]; refused {
			plan.Entries = append(plan.Entries, entry)
		}
	}
	for i := range plan.Refused {
		sort.Strings(plan.Refused[i])
		plan.Refused[i] = slices.Compact(plan.Refused[i])
		sort.Strings(plan.RefusedPaths[i])
		plan.RefusedPaths[i] = slices.Compact(plan.RefusedPaths[i])
	}
	sort.Slice(plan.Entries, func(i, j int) bool {
		left, right := plan.Entries[i], plan.Entries[j]
		if left.File != right.File {
			return left.File < right.File
		}
		leftKey := string(left.Entry.Kind) + "\x00" + left.Entry.Container + "\x00" + left.Entry.Key
		rightKey := string(right.Entry.Kind) + "\x00" + right.Entry.Container + "\x00" + right.Entry.Key
		return leftKey < rightKey
	})
	sort.Slice(plan.Tombstones, func(i, j int) bool {
		left, right := plan.Tombstones[i], plan.Tombstones[j]
		return left.PackageID+"\x00"+left.File+"\x00"+left.Container+"\x00"+left.Key <
			right.PackageID+"\x00"+right.File+"\x00"+right.Container+"\x00"+right.Key
	})
	sort.Strings(plan.CededEntries)
	plan.CededEntries = slices.Compact(plan.CededEntries)
	for file := range plan.RemovedEntries {
		sort.Strings(plan.RemovedEntries[file])
		plan.RemovedEntries[file] = slices.Compact(plan.RemovedEntries[file])
	}
	return plan, nil
}

func profileEntryPath(file, container, key string) string {
	return file + "/" + container + "/" + key
}

func profileOwnershipEntry(file string, claim profileAggregateClaim) ownership.ProfileEntry {
	return ownership.ProfileEntry{File: file, Entry: ownership.Entry{
		Kind: ownership.KindProfileEntry, Container: claim.container, Key: claim.key,
		IdentityDigest: ownership.ProfileEntryIdentityDigest(claim.container, claim.key),
		ValueDigest:    claim.digest, Resource: claim.packageID, ProfileDigest: claim.profile,
	}}
}

func aggregateClaimKey(file, container, key string) string {
	return file + "\x00" + container + "\x00" + key
}

func aggregateClaimFile(key string) string {
	file, _, _ := strings.Cut(key, "\x00")
	return file
}

func aggregateDocumentEntries(doc *jsonc.Document, file string) map[string][]byte {
	out := make(map[string][]byte)
	for container, values := range doc.Root().Members() {
		if values.Kind() != jsonc.KindObject {
			continue
		}
		for key, value := range values.Members() {
			out[aggregateClaimKey(file, container, key)] = value.Canonical()
		}
	}
	return out
}

func setAggregateDocumentEntry(doc *jsonc.Document, container, key string, value []byte) (*jsonc.Document, bool) {
	root := doc.Root()
	node, ok := root.Member(container)
	if !ok {
		if !doc.SetMember(root, container, []byte("{}")) {
			return doc, false
		}
		var err error
		doc, err = jsonc.Parse("", doc.Bytes())
		if err != nil {
			return doc, false
		}
		root = doc.Root()
		node, _ = root.Member(container)
	}
	if node.Kind() != jsonc.KindObject {
		return doc, false
	}
	return doc, doc.SetMember(node, key, value)
}

func deleteAggregateDocumentEntry(doc *jsonc.Document, container, key string) bool {
	node, ok := doc.Root().Member(container)
	return ok && node.Kind() == jsonc.KindObject && doc.DeleteMember(node, key)
}

func appendCededProfileEntry(entries []ownership.CededProfileEntry, next ownership.CededProfileEntry) []ownership.CededProfileEntry {
	for _, entry := range entries {
		if entry == next {
			return entries
		}
	}
	return append(entries, next)
}

func hasProfileOwnership(entries []ownership.ProfileEntry, key string) bool {
	for _, entry := range entries {
		if aggregateClaimKey(entry.File, entry.Entry.Container, entry.Entry.Key) == key {
			return true
		}
	}
	return false
}

func profileAggregateName(profile targetprofile.Profile, file string) string {
	for name, declaration := range profile.Aggregates {
		if declaration.File == file {
			return name
		}
	}
	return ""
}
