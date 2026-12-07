package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type targetApprovalDisplay struct {
	OS                 string                          `json:"os"`
	Profile            targetprofile.Identity          `json:"profile"`
	CanonicalRoot      string                          `json:"canonical_root"`
	CanonicalStateRoot string                          `json:"canonical_state_root"`
	StateRootKey       string                          `json:"state_root_key"`
	UsedOverride       bool                            `json:"used_override"`
	CommandRoles       []string                        `json:"command_roles"`
	Executable         targetprofile.ExecutableBinding `json:"executable"`
	NoExecution        bool                            `json:"no_execution"`
	InstallationID     string                          `json:"installation_id"`
}

type targetApprovalResult struct {
	Status  string                `json:"status"`
	Binding targetApprovalDisplay `json:"binding"`
}

func writeTargetJSON(out io.Writer, value any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func newTargetCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "target", Short: "Manage target-profile selection and approval"}
	cmd.AddCommand(
		newTargetListCmd(),
		newTargetShowCmd(),
		newTargetApproveCmd(),
		newTargetToggleCmd("enable"),
		newTargetToggleCmd("disable"),
		newTargetVerifyCmd(),
		newTargetRetireCmd(),
		newTargetDryRunCmd(),
		newTargetPackCmd(),
	)
	return cmd
}

func targetConfirmationInput(cmd *cobra.Command, action string) (io.Reader, error) {
	if cmd.Flags().Changed("yes") {
		return nil, fmt.Errorf("target.confirmation-required: --yes is not supported for target %s", action)
	}
	in := cmd.InOrStdin()
	file, ok := in.(*os.File)
	if !ok || !isTerminal(file.Fd()) {
		return nil, fmt.Errorf("target.confirmation-required: target %s requires a terminal", action)
	}
	return in, nil
}

func confirmTargetLine(in io.Reader, action string) error {
	answer, readErr := bufio.NewReaderSize(in, 64).ReadSlice('\n')
	if readErr != nil || strings.TrimSpace(string(answer)) != "yes" {
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("target.confirmation-required: %s confirmation must be a complete line containing yes", action)
		}
		return fmt.Errorf("target.confirmation-required: %s was not confirmed", action)
	}
	return nil
}

func newTargetToggleCmd(action string) *cobra.Command {
	enable := action == "enable"
	short := "Disable a target profile in user config"
	if enable {
		short = "Enable a target profile in user config"
	}
	return &cobra.Command{
		Use:   action + " <target-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ws, err := discoverSyncWorkspace()
			if err != nil {
				return err
			}
			changed, err := pipeline.SetDeployedPlaceTargetEnabled(cmd.Context(), ws, args[0], enable)
			if err != nil {
				return err
			}
			state := "disabled"
			if enable {
				state = "enabled"
			}
			if !changed {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Target %s already %s.\n", args[0], state)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Target %s %s in user config.\n", args[0], state)
			return err
		},
	}
}

func newTargetApproveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approve <target-id>",
		Short: "Approve a target profile root and host commands",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := targetConfirmationInput(cmd, "approval")
			if err != nil {
				return err
			}
			ws, err := discoverSyncWorkspace()
			if err != nil {
				return err
			}
			before, err := pipeline.PrepareDeployedPlaceApproval(cmd.Context(), ws, args[0])
			if err != nil {
				return err
			}
			display := approvalDisplay(before)
			presentation, err := json.MarshalIndent(display, "", "  ")
			if err != nil {
				return fmt.Errorf("encode approval binding: %w", err)
			}
			if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Approval binding (no host commands will run; approval does not enable the target):\n%s\nType yes to approve: ", presentation); err != nil {
				return err
			}
			if err := confirmTargetLine(in, "approval"); err != nil {
				return err
			}
			current, err := pipeline.PrepareDeployedPlaceApproval(cmd.Context(), ws, args[0])
			if err != nil {
				return err
			}
			if err := before.Match(current); err != nil {
				return fmt.Errorf("target.approval.context-changed: %w", err)
			}
			if err := cmd.Context().Err(); err != nil {
				return fmt.Errorf("target.confirmation-required: approval interrupted: %w", err)
			}
			if err := targetprofile.RecordApproval(current); err != nil {
				return err
			}
			result := targetApprovalResult{Status: "approved", Binding: approvalDisplay(current)}
			if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput {
				return writeTargetJSON(cmd.OutOrStdout(), result)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Target %s approval recorded; future installation ID for this approved root: %s. This does not enable or install the target.\n",
				current.Profile.TargetID, pipeline.PlaceInstallationID(current))
			return err
		},
	}
	cmd.Flags().Bool("yes", false, "Skip confirmation (not supported)")
	_ = cmd.Flags().MarkHidden("yes")
	cmd.Flags().Bool("json", false, "Print the approval result as JSON")
	return cmd
}

func newTargetRetireCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "retire <installation-id>",
		Short: "Remove owned files and aggregate entries for an installation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := targetConfirmationInput(cmd, "retirement")
			if err != nil {
				return err
			}
			registerRetirement, registerErr := pipeline.PrepareRegisterRetirement(cmd.Context(), args[0])
			if registerErr == nil {
				preview := registerRetirement.Preview()
				if err := confirmTargetRetirement(cmd, in, preview); err != nil {
					return err
				}
				if err := pipeline.CommitPreparedRegisterRetirement(cmd.Context(), registerRetirement); err != nil {
					return err
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Retired %s. Removed: %s. Ceded: %s.\n",
					preview.InstallationID, formatRetirementPaths(preview.Remove),
					formatRetirementPaths(preview.Ceded)); err != nil {
					return err
				}
				if len(preview.RemoveEntries) != 0 {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed aggregate entries: %s\n",
						formatRetirementEntries(preview.RemoveEntries))
				}
				return err
			}
			if !errors.Is(registerErr, pipeline.ErrNoRegisterInstallation) {
				return registerErr
			}
			prepared, err := pipeline.PreparePlaceRetirement(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			preview := prepared.Preview()
			if err := confirmTargetRetirement(cmd, in, preview); err != nil {
				return err
			}
			result, err := pipeline.CommitPreparedPlaceRetirement(cmd.Context(), prepared)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Retired %s. Removed: %s. Ceded: %s.\n",
				preview.InstallationID, formatRetirementPaths(result.Removed), formatRetirementPaths(result.Ceded)); err != nil {
				return err
			}
			if len(result.RemovedEntries) != 0 {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed aggregate entries: %s\n",
					formatRetirementEntries(result.RemovedEntries))
			}
			return err
		},
	}
	cmd.Flags().Bool("yes", false, "Skip confirmation (not supported)")
	_ = cmd.Flags().MarkHidden("yes")
	return cmd
}

func confirmTargetRetirement(cmd *cobra.Command, in io.Reader, preview pipeline.PlaceRetirementPreview) error {
	if _, err := fmt.Fprintf(cmd.ErrOrStderr(),
		"Retire installation %s for target %s at %q (state %q)?\nRemove:\n%s\nCede:\n%s\n%sType yes to retire: ",
		preview.InstallationID, preview.TargetID, preview.CanonicalRoot, preview.StateRoot,
		formatRetirementPaths(preview.Remove), formatRetirementPaths(preview.Ceded),
		retirementEntryPreview(preview.RemoveEntries)); err != nil {
		return err
	}
	return confirmTargetLine(in, "retirement")
}

func retirementEntryPreview(entries []string) string {
	if len(entries) == 0 {
		return ""
	}
	return "Remove aggregate entries:\n" + formatRetirementEntries(entries) + "\n"
}

func formatRetirementPaths(paths []string) string {
	if len(paths) == 0 {
		return "(none)"
	}
	return strings.Join(paths, ", ")
}

func formatRetirementEntries(entries []string) string {
	if len(entries) == 0 {
		return "(none)"
	}
	quoted := make([]string, len(entries))
	for i, entry := range entries {
		quoted[i] = strconv.Quote(entry)
	}
	return strings.Join(quoted, ", ")
}

func newTargetVerifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify " + nameutil.PlaceKindDisplayFormat + "/<name>",
		Short: "Run the approved verification check for an installed target package",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kindToken, name, hasSeparator := strings.Cut(args[0], "/")
			if !hasSeparator || strings.Contains(name, "/") {
				return fmt.Errorf("target.place.package-invalid: expected %s/<name>", nameutil.PlaceKindDisplayFormat)
			}
			kind, ok := nameutil.ParsePlaceKindDisplay(kindToken)
			if !ok || !nameutil.IsPlacePackageName(name) {
				return fmt.Errorf("target.place.package-invalid: expected %s/<name>", nameutil.PlaceKindDisplayFormat)
			}
			installationID, _ := cmd.Flags().GetString("installation")
			if installationID == "" {
				return fmt.Errorf("target.place.installation-unavailable: --installation is required")
			}
			ws, err := discoverSyncWorkspace()
			if err != nil {
				return err
			}
			result, verifyErr := pipeline.VerifyDeployedPlace(cmd.Context(), ws, kind, name, installationID)
			if result.Outcome != "" {
				if err := writePlaceVerificationResult(cmd.OutOrStdout(), kind, name, result); err != nil {
					return errors.Join(verifyErr, err)
				}
			}
			return verifyErr
		},
	}
	cmd.Flags().String("installation", "", "Current approved-root installation ID")
	_ = cmd.MarkFlagRequired("installation")
	return cmd
}

func writePlaceVerificationResult(out io.Writer, kind, name string, result ownership.PlaceVerification) error {
	version := result.HostVersionStatus
	if result.HostVersion != "" {
		version = result.HostVersion + " (" + result.HostVersionStatus + ")"
	}
	_, err := fmt.Fprintf(out,
		"Verified %s/%s with check %s: %s (package %s, profile %s, generation %s, host version %s, evidence %s).\n",
		nameutil.FormatPlaceKindDisplay(kind), name, result.Check, result.Outcome,
		result.Binding.PackageContentDigest, result.Binding.ProfileIdentity.RevisionDigest,
		result.GenerationKey, version, result.EvidenceSource,
	)
	return err
}

func approvalDisplay(binding targetprofile.ApprovalBinding) targetApprovalDisplay {
	return targetApprovalDisplay{
		OS: binding.OS, Profile: binding.Profile, CanonicalRoot: binding.CanonicalRoot,
		CanonicalStateRoot: binding.CanonicalStateRoot, StateRootKey: binding.StateRootKey,
		UsedOverride: binding.UsedOverride, CommandRoles: binding.CommandRoles,
		Executable: binding.Executable, NoExecution: len(binding.CommandRoles) == 0,
		InstallationID: pipeline.PlaceInstallationID(binding),
	}
}
