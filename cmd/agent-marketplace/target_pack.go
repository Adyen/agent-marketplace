package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/spf13/cobra"
)

func newResourcePackCmd() *cobra.Command {
	var profilePath, sourcePath, importPath, outPath string
	cmd := &cobra.Command{
		Use:               "pack",
		Short:             "Pack a validated local resource import into a registry directory",
		Args:              cobra.NoArgs,
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, _ []string) error {
			profileBytes, err := readTargetDryRunProfile(profilePath)
			if err != nil {
				return fmt.Errorf("target.import.profile-invalid: %w", err)
			}
			manifestBytes, err := readTargetDryRunInput(importPath, 1<<20)
			if err != nil {
				return fmt.Errorf("target.import.manifest-invalid: %w", err)
			}
			sourceRoot := sourcePath
			if sourceRoot != "" {
				sourceRoot, err = filepath.Abs(sourceRoot)
				if err != nil {
					return fmt.Errorf("target.import.source-invalid: %w", err)
				}
			}
			pkg, err := targetprofile.ImportLocalPackage(profileBytes, sourceRoot, manifestBytes, targetImportPackageLimits())
			if err != nil {
				var importErr *targetprofile.ImportError
				if errors.As(err, &importErr) {
					return fmt.Errorf("%s", importErr.Error())
				}
				return fmt.Errorf("target.import.refused: %w", err)
			}
			kind := pkg.Profile.Kinds[path.Base(pkg.Kind)]
			if kind.Deliver == "register" {
				if _, err := targetprofile.ParseRegisterIdentity(*kind.Identity, pkg.Files); err != nil {
					return err
				}
			}
			sidecar, err := targetprofile.EncodePackageSidecar(pkg)
			if err != nil {
				return fmt.Errorf("target.pack.sidecar-invalid: %w", err)
			}
			if err := publishTargetPackage(outPath, pkg, sidecar, profileBytes); err != nil {
				if errors.Is(err, fs.ErrExist) {
					return fmt.Errorf("target.pack.destination-exists: %w", err)
				}
				return fmt.Errorf("target.pack.destination-invalid: %w", err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Packed %s\n", path.Join(
				"resources", pkg.TargetID, path.Base(pkg.Kind), pkg.Name,
			))
			return err
		},
	}
	cmd.Flags().StringVar(&profilePath, "adapter", "", "Path to the local adapter file or builtin:<adapter-id>")
	cmd.Flags().StringVar(&sourcePath, "source", "", "Path to the local source directory")
	cmd.Flags().StringVar(&importPath, "import", "", "Path to the resource-import/v1 manifest")
	cmd.Flags().StringVar(&outPath, "out", "", "Registry directory to receive the curated resource")
	_ = cmd.MarkFlagRequired("adapter")
	_ = cmd.MarkFlagRequired("source")
	_ = cmd.MarkFlagRequired("import")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func publishTargetPackage(outPath string, pkg targetprofile.ImportedPackage, sidecar, profileBytes []byte) error {
	if outPath == "" {
		return fmt.Errorf("%w: output registry directory is required", fsboundary.ErrUnsafePath)
	}
	outRoot, err := filepath.Abs(outPath)
	if err != nil {
		return err
	}
	rootName := filepath.Base(outRoot)
	if rootName == "." || rootName == string(filepath.Separator) {
		return fmt.Errorf("%w: output must name a registry directory", fsboundary.ErrUnsafePath)
	}
	parent, err := fsboundary.OpenDir(filepath.Dir(outRoot))
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	relative := filepath.Join(rootName, "resources", pkg.TargetID, path.Base(pkg.Kind), pkg.Name)
	return parent.PublishTree(relative, func(packageDir *fsboundary.Dir) error {
		if err := packageDir.Chmod(0o755); err != nil {
			return err
		}
		if err := writeTargetPackFile(packageDir, "agent-marketplace.yaml", sidecar, 0o644); err != nil {
			return err
		}
		payloadDir, err := packageDir.EnsurePath("payload")
		if err != nil {
			return err
		}
		if err := payloadDir.Chmod(0o755); err != nil {
			_ = payloadDir.Close()
			return err
		}
		if err := payloadDir.Close(); err != nil {
			return err
		}
		for _, file := range pkg.Files {
			if err := writeTargetPackFile(packageDir, filepath.Join("payload", filepath.FromSlash(file.SourcePath)), file.Bytes, os.FileMode(file.Mode)); err != nil {
				return err
			}
		}
		for _, file := range pkg.DisplayPayload {
			if err := writeTargetPackFile(packageDir, filepath.FromSlash(file.SourcePath), file.Bytes, os.FileMode(file.Mode)); err != nil {
				return err
			}
		}
		if _, err := targetprofile.LoadPackageDirectory(packageDir, profileBytes, pkg.Identity, targetImportPackageLimits()); err != nil {
			return fmt.Errorf("target.pack.staged-package-invalid: %w", err)
		}
		return nil
	})
}

func writeTargetPackFile(root *fsboundary.Dir, name string, data []byte, mode os.FileMode) error {
	name = filepath.Clean(name)
	parentPath := filepath.Dir(name)
	parent := root
	if parentPath != "." {
		var err error
		parent, err = root.EnsurePath(parentPath)
		if err != nil {
			return err
		}
		defer func() { _ = parent.Close() }()
		if err := parent.Chmod(0o755); err != nil {
			return err
		}
	}
	native, err := parent.NativeRoot()
	if err != nil {
		return err
	}
	file, err := native.OpenFile(filepath.Base(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	rootCloseErr := native.Close()
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			err = fmt.Errorf("%w: staged package path already exists", fsboundary.ErrUnsafePath)
		}
		return errors.Join(err, rootCloseErr)
	}
	if rootCloseErr != nil {
		return errors.Join(rootCloseErr, file.Close())
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Chmod(mode)
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if syncErr := parent.Sync(); syncErr != nil {
		writeErr = errors.Join(writeErr, syncErr)
	}
	return errors.Join(writeErr, closeErr)
}
