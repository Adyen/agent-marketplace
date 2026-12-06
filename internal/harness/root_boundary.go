package harness

import (
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/harness/internal/destinationpath"
)

func ValidateDestinationRoot(machineScope bool, repoRoot, homeDir, root string) error {
	return destinationPath(machineScope, repoRoot, homeDir, root, ".", false)
}

func ValidateDestinationPath(machineScope bool, repoRoot, homeDir, root, sub string) error {
	return destinationPath(machineScope, repoRoot, homeDir, root, sub, false)
}

func destinationPath(machineScope bool, repoRoot, homeDir, root, sub string, create bool) error {
	directory, err := CaptureDestinationPath(machineScope, repoRoot, homeDir, root, sub, create)
	if err != nil || directory == nil {
		return err
	}
	return directory.Close()
}

func CaptureDestinationPath(machineScope bool, repoRoot, homeDir, root, sub string, create bool) (*fsboundary.Dir, error) {
	return destinationpath.CaptureDestinationPath(machineScope, repoRoot, homeDir, root, sub, create)
}
