package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type targetDryRunReport struct {
	SchemaVersion    int                                `json:"schema_version"`
	Status           string                             `json:"status"`
	Profile          targetDryRunProfile                `json:"adapter"`
	Package          targetDryRunPackage                `json:"resource"`
	Mappings         []targetprofile.ImportMapping      `json:"mappings"`
	Fragments        []targetprofile.ImportFragment     `json:"fragments,omitempty"`
	ExcludedFiles    []targetprofile.ImportExcludedFile `json:"excluded_files"`
	Requirements     []targetDryRunRequirement          `json:"requirements"`
	ManualSetup      []targetDryRunSetup                `json:"manual_setup"`
	DestinationCheck targetDryRunDestinationCheck       `json:"destination_check"`
	Diagnostics      []targetDryRunDiagnostic           `json:"diagnostics"`
}

type targetDryRunProfile struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type targetDryRunPackage struct {
	TargetID string `json:"adapter_id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
}

type targetDryRunRequirement struct {
	Ref    string `json:"ref"`
	Status string `json:"status"`
}

type targetDryRunSetup struct {
	Status string `json:"status"`
	Text   string `json:"text"`
}

type targetDryRunDestinationCheck struct {
	Status           string                                `json:"status"`
	Conflicts        []targetDryRunConflict                `json:"conflicts"`
	OwnershipChanges []pipeline.PlaceImportOwnershipChange `json:"ownership_changes"`
}

type targetDryRunConflict struct {
	DestinationPath string `json:"destination_path"`
	Code            string `json:"code"`
	Reason          string `json:"reason"`
}

type targetDryRunDiagnostic struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

func newResourceValidateCmd() *cobra.Command {
	var profilePath, sourcePath, importPath, packagePath, destinationPath string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate a local adapter resource without changing state",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			report := targetDryRunReport{
				SchemaVersion: 1, Status: "refused",
				Mappings:      []targetprofile.ImportMapping{},
				Fragments:     []targetprofile.ImportFragment{},
				ExcludedFiles: []targetprofile.ImportExcludedFile{},
				Requirements:  []targetDryRunRequirement{},
				ManualSetup:   []targetDryRunSetup{},
				DestinationCheck: targetDryRunDestinationCheck{
					Status: "not-requested", Conflicts: []targetDryRunConflict{},
					OwnershipChanges: []pipeline.PlaceImportOwnershipChange{},
				},
				Diagnostics: []targetDryRunDiagnostic{},
			}
			refuse := func(code, path, message string) error {
				report.Status = "refused"
				report.Diagnostics = append(report.Diagnostics, targetDryRunDiagnostic{
					Code: code, Path: path, Message: message,
				})
				return writeTargetDryRunReport(cmd, report, fmt.Errorf("%s", code), jsonOutput)
			}
			destinationRequested := cmd.Flags().Changed("destination")
			if destinationRequested {
				report.DestinationCheck.Status = "refused"
			}
			profileBytes, err := readTargetDryRunProfile(profilePath)
			if err != nil {
				return refuse("target.import.profile-invalid", profilePath, err.Error())
			}
			limits := targetImportPackageLimits()
			var imported targetprofile.ImportedPackage
			if cmd.Flags().Changed("resource") {
				if cmd.Flags().Changed("source") || cmd.Flags().Changed("import") {
					return refuse("target.import.mode-conflict", packagePath, "--resource cannot be combined with --source or --import")
				}
				if packagePath == "" {
					return refuse("target.import.package-invalid", packagePath, "a curated resource directory is required")
				}
				identity, err := targetprofile.IdentityForProfile(profileBytes)
				if err != nil {
					return refuse("target.import.profile-invalid", profilePath, err.Error())
				}
				packageRoot, err := filepath.Abs(packagePath)
				if err != nil {
					return refuse("target.import.package-invalid", packagePath, err.Error())
				}
				pkg, err := fsboundary.OpenDir(packageRoot)
				if err != nil {
					return refuse("target.import.package-invalid", packagePath, err.Error())
				}
				loaded, loadErr := targetprofile.LoadPackageDirectory(pkg, profileBytes, identity, limits)
				closeErr := pkg.Close()
				if loadErr != nil {
					return refuse("target.import.package-invalid", packagePath, loadErr.Error())
				}
				if closeErr != nil {
					return refuse("target.import.package-invalid", packagePath, closeErr.Error())
				}
				excluded := make([]targetprofile.ImportExcludedFile, 0, len(loaded.DisplayFiles))
				for _, display := range loaded.DisplayFiles {
					excluded = append(excluded, targetprofile.ImportExcludedFile{
						SourcePath: display, Reason: "display",
					})
				}
				imported = targetprofile.ImportedPackage{
					Identity: loaded.Binding.ProfileIdentity, Profile: loaded.Profile,
					TargetID: loaded.TargetID, Kind: loaded.Kind, Name: loaded.Name,
					Files: loaded.Files, Metadata: loaded.Metadata,
					ExcludedFiles: excluded, Binding: loaded.Binding,
				}
			} else {
				if !cmd.Flags().Changed("source") || !cmd.Flags().Changed("import") {
					return fmt.Errorf("required flags: --source and --import, or --resource")
				}
				manifestBytes, err := readTargetDryRunInput(importPath, 1<<20)
				if err != nil {
					return refuse("target.import.manifest-invalid", importPath, err.Error())
				}
				sourceRoot := sourcePath
				if sourceRoot != "" {
					sourceRoot, err = filepath.Abs(sourceRoot)
					if err != nil {
						return refuse("target.import.source-invalid", sourcePath, err.Error())
					}
				}
				imported, err = targetprofile.ImportLocalPackage(profileBytes, sourceRoot, manifestBytes, limits)
				if err != nil {
					var importErr *targetprofile.ImportError
					if errors.As(err, &importErr) {
						path := importErr.Path
						if !importErr.LiteralPath {
							switch {
							case path == "profile":
								path = profilePath
							case path == "manifest" || strings.HasPrefix(path, "manifest."):
								path = importPath
							}
						}
						return refuse(importErr.Code, path, importErr.Error())
					}
					return refuse("target.import.refused", sourcePath, err.Error())
				}
			}
			report.Profile = targetDryRunProfile{
				ID: imported.Profile.ID, Revision: imported.Identity.RevisionDigest,
			}
			report.Package = targetDryRunPackage{
				TargetID: imported.TargetID, Kind: imported.Kind, Name: imported.Name,
			}
			for _, file := range imported.Files {
				if file.Aggregate != "" {
					report.Fragments = append(report.Fragments, targetprofile.ImportFragment{
						Aggregate: file.Aggregate, SourcePath: file.SourcePath,
					})
					continue
				}
				report.Mappings = append(report.Mappings, targetprofile.ImportMapping{
					SourcePath: file.SourcePath, DestinationPath: file.DestinationPath,
				})
			}
			report.ExcludedFiles = append(report.ExcludedFiles, imported.ExcludedFiles...)
			for _, requirement := range imported.Metadata.Requires {
				report.Requirements = append(report.Requirements, targetDryRunRequirement{
					Ref: targetDryRunRequirementRef(requirement), Status: "unmet",
				})
			}
			for _, note := range imported.Metadata.ManualSetup {
				report.ManualSetup = append(report.ManualSetup, targetDryRunSetup{
					Status: "pending", Text: note,
				})
			}
			if destinationRequested {
				preview, err := pipeline.PreviewLocalPlaceImport(destinationPath, imported)
				if err != nil {
					code := "target.import.destination-invalid"
					if errors.Is(err, dependencytxn.ErrRecoveryRequired) {
						code = "dependency.recovery-required"
					}
					return refuse(code, destinationPath, err.Error())
				}
				report.DestinationCheck.Status = "checked"
				for _, conflict := range preview.Conflicts {
					report.DestinationCheck.Conflicts = append(report.DestinationCheck.Conflicts, targetDryRunConflict{
						DestinationPath: conflict.Path,
						Code:            "target.import.destination-conflict",
						Reason:          conflict.Reason,
					})
					report.Diagnostics = append(report.Diagnostics, targetDryRunDiagnostic{
						Code: "target.import.destination-conflict", Path: conflict.Path,
						Message: conflict.Reason,
					})
				}
				if len(preview.Conflicts) != 0 {
					report.DestinationCheck.OwnershipChanges = []pipeline.PlaceImportOwnershipChange{}
					return writeTargetDryRunReport(cmd, report, errors.New("target.import.destination-conflict"), jsonOutput)
				}
				report.DestinationCheck.OwnershipChanges = preview.OwnershipChanges
			}
			report.Status = "valid"
			return writeTargetDryRunReport(cmd, report, nil, jsonOutput)
		},
	}
	cmd.Flags().StringVar(&profilePath, "adapter", "", "Path to the local adapter file or builtin:<adapter-id>")
	cmd.Flags().StringVar(&sourcePath, "source", "", "Path to the local source directory")
	cmd.Flags().StringVar(&importPath, "import", "", "Path to the resource-import/v1 manifest")
	cmd.Flags().StringVar(&packagePath, "resource", "", "Path to a curated adapter resource directory")
	cmd.Flags().StringVar(&destinationPath, "destination", "", "Existing local directory to preview")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print the report as JSON")
	_ = cmd.MarkFlagRequired("adapter")
	return cmd
}

func readTargetDryRunProfile(value string) ([]byte, error) {
	if targetID, ok := strings.CutPrefix(value, "builtin:"); ok {
		raw, _, err := targetprofile.BuiltinProfile(targetID)
		return raw, err
	}
	return readTargetDryRunInput(value, targetprofile.MaxProfileBytes)
}

func targetImportPackageLimits() targetprofile.PackageLimits {
	return targetprofile.PackageLimits{FileCount: 1024, FileBytes: 2 << 20, TotalBytes: 100 << 20}
}

func writeTargetDryRunReport(cmd *cobra.Command, report targetDryRunReport, resultErr error, jsonOutput bool) error {
	if jsonOutput {
		if err := writeTargetJSON(cmd.OutOrStdout(), report); err != nil {
			return fmt.Errorf("encode target dry-run report: %w", err)
		}
	} else {
		if _, err := io.WriteString(cmd.OutOrStdout(), formatTargetDryRunReport(report)); err != nil {
			return fmt.Errorf("write target dry-run report: %w", err)
		}
	}
	return resultErr
}

func formatTargetDryRunReport(report targetDryRunReport) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Status: %s\n", strings.ToUpper(report.Status))
	fmt.Fprintf(&out, "Adapter: %s\n", strconv.Quote(report.Profile.ID))
	fmt.Fprintf(&out, "Adapter revision: %s\n", strconv.Quote(report.Profile.Revision))
	fmt.Fprintf(&out, "Resource: %s (%s, %s)\n",
		strconv.Quote(report.Package.TargetID),
		strconv.Quote(report.Package.Kind),
		strconv.Quote(report.Package.Name))

	if len(report.Mappings) == 0 {
		out.WriteString("Mappings: none\n")
	} else {
		fmt.Fprintf(&out, "Mappings (%d):\n", len(report.Mappings))
		for _, mapping := range report.Mappings {
			fmt.Fprintf(&out, "  %s -> %s\n",
				strconv.Quote(mapping.SourcePath), strconv.Quote(mapping.DestinationPath))
		}
	}
	if len(report.Fragments) == 0 {
		out.WriteString("Fragments: none\n")
	} else {
		fmt.Fprintf(&out, "Fragments (%d):\n", len(report.Fragments))
		for _, fragment := range report.Fragments {
			fmt.Fprintf(&out, "  %s: %s\n",
				strconv.Quote(fragment.Aggregate), strconv.Quote(fragment.SourcePath))
		}
	}
	if len(report.ExcludedFiles) == 0 {
		out.WriteString("Excluded files: none\n")
	} else {
		fmt.Fprintf(&out, "Excluded files (%d):\n", len(report.ExcludedFiles))
		for _, file := range report.ExcludedFiles {
			fmt.Fprintf(&out, "  %s (%s)\n",
				strconv.Quote(file.SourcePath), strconv.Quote(file.Reason))
		}
	}
	if len(report.Requirements) == 0 {
		out.WriteString("Requirements: none\n")
	} else {
		fmt.Fprintf(&out, "Requirements (%d):\n", len(report.Requirements))
		for _, requirement := range report.Requirements {
			fmt.Fprintf(&out, "  %s (%s)\n",
				strconv.Quote(requirement.Ref), strconv.Quote(requirement.Status))
		}
	}
	if len(report.ManualSetup) == 0 {
		out.WriteString("Manual setup: none\n")
	} else {
		fmt.Fprintf(&out, "Manual setup (%d):\n", len(report.ManualSetup))
		for _, setup := range report.ManualSetup {
			fmt.Fprintf(&out, "  %s: %s\n",
				strconv.Quote(setup.Status), strconv.Quote(setup.Text))
		}
	}

	destinationStatus := report.DestinationCheck.Status
	if report.Status == "refused" && destinationStatus == "checked" && len(report.DestinationCheck.Conflicts) > 0 {
		destinationStatus = "refused"
	}
	fmt.Fprintf(&out, "Destination check: %s\n", strings.ToUpper(strings.ReplaceAll(destinationStatus, "-", " ")))
	if len(report.DestinationCheck.OwnershipChanges) == 0 {
		out.WriteString("Destination claims: none\n")
	} else {
		fmt.Fprintf(&out, "Destination claims (%d):\n", len(report.DestinationCheck.OwnershipChanges))
		for _, claim := range report.DestinationCheck.OwnershipChanges {
			fmt.Fprintf(&out, "  %s (%s)\n",
				strconv.Quote(claim.DestinationPath), strconv.Quote(claim.Action))
		}
	}
	if len(report.DestinationCheck.Conflicts) == 0 {
		out.WriteString("Destination conflicts: none\n")
	} else {
		fmt.Fprintf(&out, "Destination conflicts (%d):\n", len(report.DestinationCheck.Conflicts))
		for _, conflict := range report.DestinationCheck.Conflicts {
			fmt.Fprintf(&out, "  %s (%s): %s\n",
				strconv.Quote(conflict.DestinationPath),
				strconv.Quote(conflict.Code),
				strconv.Quote(conflict.Reason))
		}
	}
	if len(report.Diagnostics) == 0 {
		out.WriteString("Diagnostics: none\n")
	} else {
		fmt.Fprintf(&out, "Diagnostics (%d):\n", len(report.Diagnostics))
		for _, diagnostic := range report.Diagnostics {
			fmt.Fprintf(&out, "  %s at %s: %s\n",
				strconv.Quote(diagnostic.Code),
				strconv.Quote(diagnostic.Path),
				strconv.Quote(diagnostic.Message))
		}
	}
	return out.String()
}

func readTargetDryRunInput(path string, limit int64) ([]byte, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve input path: %w", err)
	}
	parent, err := fsboundary.OpenDir(filepath.Dir(absolute))
	if err != nil {
		return nil, fmt.Errorf("open input parent: %w", err)
	}
	defer func() { _ = parent.Close() }()
	data, identity, err := parent.ReadFile(filepath.Base(absolute), limit)
	if err != nil {
		return nil, fmt.Errorf("read input: %w", err)
	}
	if !identity.Mode.IsRegular() {
		return nil, errors.New("input is not a regular file")
	}
	return data, nil
}

func targetDryRunRequirementRef(requirement yaml.Node) string {
	if requirement.Kind == yaml.ScalarNode {
		return requirement.Value
	}
	values := make(map[string]string, len(requirement.Content)/2)
	for i := 0; i+1 < len(requirement.Content); i += 2 {
		values[requirement.Content[i].Value] = requirement.Content[i+1].Value
	}
	ref := values["kind"] + ":" + values["name"]
	var qualifiers []string
	for _, field := range []string{"registry", "path"} {
		if value := values[field]; value != "" {
			qualifiers = append(qualifiers, fmt.Sprintf("%s=%q", field, value))
		}
	}
	if len(qualifiers) != 0 {
		ref += " [" + strings.Join(qualifiers, ", ") + "]"
	}
	return ref
}
