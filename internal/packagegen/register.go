package packagegen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

type RegisterInput struct {
	Binding        targetprofile.Binding
	RegistrationID string
	Files          []targetprofile.PackageFile
}

func PlanRegister(input RegisterInput) (Generation, error) {
	if err := targetprofile.ValidateRegistrationID(input.RegistrationID); err != nil {
		return Generation{}, err
	}
	binding, err := targetprofile.BuildBinding(input.Binding.ProfileIdentity, input.Files)
	if err != nil {
		return Generation{}, err
	}
	if binding != input.Binding {
		return Generation{}, fmt.Errorf("packagegen: register binding does not match its files")
	}
	stateRoot, err := StateRoot()
	if err != nil {
		return Generation{}, err
	}
	h := sha256.New()
	for _, value := range []string{
		"agent-marketplace/register-generation/v1",
		input.Binding.ProfileIdentity.TargetID,
		input.Binding.ProfileIdentity.SourceID,
		input.Binding.ProfileIdentity.RevisionDigest,
		input.Binding.PackageContentDigest,
		input.Binding.DeliveryMappingDigest,
		input.RegistrationID,
	} {
		writeIdentity(h, value)
	}
	key := hex.EncodeToString(h.Sum(nil))
	return Generation{Key: key, Path: filepath.Join(stateRoot, "packages", key)}, nil
}

func PublishRegisterUnderPackagesLock(input RegisterInput) (Generation, error) {
	files := make([]targetprofile.PackageFile, len(input.Files))
	for i, file := range input.Files {
		file.Bytes = append([]byte(nil), file.Bytes...)
		files[i] = file
	}
	input.Files = files
	generation, err := PlanRegister(input)
	if err != nil {
		return Generation{}, err
	}
	packagesDir := filepath.Dir(generation.Path)
	if err := requireDirectory(packagesDir); err != nil {
		return Generation{}, err
	}
	ordered := append([]targetprofile.PackageFile(nil), input.Files...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].SourcePath < ordered[j].SourcePath })
	paths := make([]string, len(ordered))
	for i := range ordered {
		paths[i] = ordered[i].SourcePath
	}
	_, err = publishGeneration(generation, packagesDir, paths, func(stage string, index int) error {
		file := ordered[index]
		return writeGenerationFile(stage, file.SourcePath, file.Bytes, file.Mode)
	}, func(path string) error {
		return verifyPlaceGeneration(path, ordered)
	}, syncDirectory)
	if err != nil {
		return Generation{}, err
	}
	return generation, nil
}
