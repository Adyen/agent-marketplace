package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type packageWitnesses struct {
	pkg   string
	tests []string
}

var windowsPackages = []packageWitnesses{
	{
		"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc",
		[]string{"TestJSONReadersRetainAcceptedDepthAndNativeBytes", "TestJSONReadersRetainNestedDiagnosticPaths"},
	},
	{
		"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/windowstest",
		[]string{"TestWindowsCompilerRoundTripsConvertedSkill", "TestWindowsCompilerRefusesPruningBeforeWrites"},
	},
	{
		"github.com/Adyen/agent-marketplace/pkg/marketplace/config",
		[]string{"TestAdministrationOIDCSecretResolution"},
	},
	{
		"github.com/Adyen/agent-marketplace/internal/backup/internal/windowstest",
		[]string{
			"TestWindowsOrdinaryBackupCreateListRotate",
			"TestWindowsOrdinaryBackupRefusesReplacements",
			"TestWindowsFailedBackupCleansUpItsHardLinkedArchive",
		},
	},
	{
		"github.com/Adyen/agent-marketplace/internal/fsboundary",
		[]string{
			"TestDirectoryCreationsCleansUpWhenReopeningFails",
			"TestDirectoryCreationsRemoveOnlyOwnedEmptyDirectories",
			"TestSourceFSStatRegularFile",
			"TestSourceFSStatRejectsSizeChangeAfterOpen",
			"TestWindowsCreateTempRefusesSpecialPatterns",
			"TestWindowsOperationsStayBoundToTheCapturedDirectory",
			"TestWindowsPublishPreservesLateArrival",
			"TestWindowsPublishReadOnlyStagedFile",
			"TestWindowsPublishRefusesStagedFileReplacement",
			"TestWindowsPublishReplacesAndCreatesDestinations",
			"TestWindowsRefusesHardLinkedLeaf",
			"TestWindowsRefusesLinks",
			"TestWindowsRefusesSpecialNames",
			"TestWindowsRenameAndUnlinkRefuseHardLinks",
			"TestWindowsRenameRefusesJunctions",
		},
	},
	{
		"github.com/Adyen/agent-marketplace/internal/harness/internal/destinationpath",
		[]string{"TestWindowsMachineHarnessRootJunctionIsRefused"},
	},
}

func runWindowsPackages(packages []packageWitnesses, out io.Writer, command func(string) *exec.Cmd) error {
	if len(packages) == 0 {
		return errors.New("no Windows packages declared")
	}
	seen := make(map[string]bool)
	for _, p := range packages {
		if strings.TrimSpace(p.pkg) == "" || len(p.tests) == 0 || seen[p.pkg] {
			return fmt.Errorf("invalid Windows package declaration %q", p.pkg)
		}
		seen[p.pkg] = true
		for _, name := range p.tests {
			if strings.TrimSpace(name) == "" || strings.Contains(name, "/") {
				return fmt.Errorf("invalid required test %q in %s", name, p.pkg)
			}
		}
	}
	var failures []error
	for _, p := range packages {
		_, _ = fmt.Fprintf(out, "witness-check: package %s\n", p.pkg)
		for _, name := range p.tests {
			_, _ = fmt.Fprintf(out, "witness-check: required %s\n", name)
		}
		file, err := os.CreateTemp("", "windows-witness-*.json")
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: create event stream: %w", p.pkg, err))
			continue
		}
		cmd := command(p.pkg)
		cmd.Stdout, cmd.Stderr = file, out
		producerErr := cmd.Run()
		_, seekErr := file.Seek(0, io.SeekStart)
		var checkErr error
		if seekErr == nil {
			checkErr = checkPackage(file, out, p.tests, p.pkg)
		}
		closeErr := file.Close()
		removeErr := os.Remove(file.Name())
		if err := errors.Join(producerErr, seekErr, checkErr, closeErr, removeErr); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", p.pkg, err))
		}
	}
	return errors.Join(failures...)
}
