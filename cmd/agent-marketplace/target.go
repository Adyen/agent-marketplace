package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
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
	Adapter            targetprofile.Identity          `json:"adapter"`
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
	Enabled bool                  `json:"enabled,omitempty"`
	Binding targetApprovalDisplay `json:"binding"`
}

func writeTargetJSON(out io.Writer, value any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func newAdapterCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "adapter", Short: "Manage adapter selection, trust, and installations"}
	cmd.AddCommand(
		newAdapterListCmd(),
		newAdapterShowCmd(),
		newAdapterTrustCmd(),
		newAdapterToggleCmd("enable"),
		newAdapterToggleCmd("disable"),
		newAdapterRetireCmd(),
	)
	return cmd
}

func newResourceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "resource", Short: "Validate, pack, and verify adapter resources"}
	cmd.AddCommand(
		newResourceValidateCmd(),
		newResourcePackCmd(),
		newResourceVerifyCmd(),
	)
	return cmd
}

func targetConfirmationInput(cmd *cobra.Command, action string) (io.Reader, error) {
	if cmd.Flags().Changed("yes") {
		return nil, fmt.Errorf("target.confirmation-required: --yes is not supported for adapter %s", action)
	}
	in := cmd.InOrStdin()
	file, ok := in.(*os.File)
	if !ok || !isTerminal(file.Fd()) {
		return nil, fmt.Errorf("target.confirmation-required: adapter %s requires a terminal", action)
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

func newAdapterToggleCmd(action string) *cobra.Command {
	enable := action == "enable"
	short := "Disable an adapter in user config"
	if enable {
		short = "Enable an adapter in user config"
	}
	return &cobra.Command{
		Use:   action + " <adapter-id>",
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
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Adapter %s already %s.\n", args[0], state)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Adapter %s %s in user config.\n", args[0], state)
			return err
		},
	}
}

func newAdapterTrustCmd() *cobra.Command {
	var enableAfter bool
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "trust <adapter-id>",
		Short: "Grant trust for an adapter's directory and host commands",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := targetConfirmationInput(cmd, "trust")
			if err != nil {
				return err
			}
			ws, err := discoverSyncWorkspace()
			if err != nil {
				return err
			}
			preview, err := pipeline.PrepareDeployedPlaceTrust(cmd.Context(), ws, args[0])
			if err != nil {
				return err
			}
			if _, err := io.WriteString(cmd.ErrOrStderr(), formatAdapterTrustPrompt(preview, enableAfter)); err != nil {
				return err
			}
			if err := confirmTargetLine(in, "trust"); err != nil {
				return err
			}
			current, err := pipeline.PrepareDeployedPlaceApproval(cmd.Context(), ws, args[0])
			if err != nil {
				return err
			}
			if err := preview.Binding.Match(current); err != nil {
				return fmt.Errorf("target.approval.context-changed: %w", err)
			}
			if err := cmd.Context().Err(); err != nil {
				return fmt.Errorf("target.confirmation-required: trust interrupted: %w", err)
			}
			if err := targetprofile.RecordApproval(current); err != nil {
				return err
			}
			if enableAfter {
				if _, err := pipeline.SetDeployedPlaceTargetEnabled(cmd.Context(), ws, args[0], true); err != nil {
					return err
				}
			}
			result := targetApprovalResult{Status: "trusted", Enabled: enableAfter, Binding: approvalDisplay(current)}
			if jsonOutput {
				return writeTargetJSON(cmd.OutOrStdout(), result)
			}
			installID := pipeline.PlaceInstallationID(current)
			if enableAfter {
				_, err = fmt.Fprintf(cmd.OutOrStdout(),
					"Trusted and enabled %s (installation %s).\nNext:\n  agent-marketplace sync\n",
					terminalSafeText(current.Profile.TargetID), installID)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(),
				"Trusted %s (installation %s).\nNext:\n  agent-marketplace adapter enable %s\n  agent-marketplace sync\n",
				terminalSafeText(current.Profile.TargetID), installID, terminalSafeText(current.Profile.TargetID))
			return err
		},
	}
	cmd.Flags().Bool("yes", false, "Skip confirmation (not supported)")
	_ = cmd.Flags().MarkHidden("yes")
	cmd.Flags().BoolVar(&enableAfter, "enable", false, "Also enable the adapter in user config after trusting")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print the trust result as JSON")
	return cmd
}

func formatAdapterTrustPrompt(preview pipeline.DeployedPlaceTrustPreview, enableAfter bool) string {
	b := preview.Binding
	p := preview.Profile
	var out strings.Builder

	label := terminalSafeText(p.Label)
	id := terminalSafeText(b.Profile.TargetID)
	if label != "" && label != id {
		fmt.Fprintf(&out, "Trust adapter: %s (%s)\n", label, id)
	} else {
		fmt.Fprintf(&out, "Trust adapter: %s\n", id)
	}
	fmt.Fprintf(&out, "  Adapter:     %s (%s)\n", terminalSafeText(b.Profile.SourceID), shortDigest(b.Profile.RevisionDigest))
	fmt.Fprintf(&out, "  Target dir:  %s\n", terminalSafeText(b.CanonicalRoot))
	if writePaths := adapterWriteSummary(p); len(writePaths) > 0 {
		fmt.Fprintf(&out, "  May write:   %s\n", strings.Join(writePaths, ", "))
	} else {
		out.WriteString("  May write:   (none)\n")
	}
	if len(b.CommandRoles) == 0 {
		out.WriteString("  May run:     none (no host commands)\n")
	} else {
		fmt.Fprintf(&out, "  May run:     %s (%s)\n",
			terminalSafeText(b.Executable.CanonicalPath), shortDigest(b.Executable.SHA256))
		for _, role := range b.CommandRoles {
			fmt.Fprintf(&out, "                 %s: %s\n", terminalSafeText(role), terminalSafeText(describeAdapterCommandRole(p, role)))
		}
	}
	fmt.Fprintf(&out, "  Selected:    %s\n", formatSelectedResourcesSummary(preview.SelectedKinds))
	if enableAfter {
		fmt.Fprintf(&out, "\nNothing runs or installs yet; confirming grants trust and enables %s in user config.\nType yes to trust: ", id)
	} else {
		out.WriteString("\nNothing runs or writes yet; trust only grants permission for this root and binary.\nType yes to trust: ")
	}
	return out.String()
}

func shortDigest(digest string) string {
	if rest, ok := strings.CutPrefix(digest, "sha256:"); ok && len(rest) > 12 {
		return "sha256:" + rest[:12] + "..."
	}
	return digest
}

func adapterWriteSummary(p targetprofile.Profile) []string {
	seen := make(map[string]struct{})
	var paths []string
	add := func(v string) {
		v = terminalSafeText(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		paths = append(paths, v)
	}
	kindNames := make([]string, 0, len(p.Kinds))
	for k := range p.Kinds {
		kindNames = append(kindNames, k)
	}
	sort.Strings(kindNames)
	for _, k := range kindNames {
		kind := p.Kinds[k]
		for _, dir := range kind.Into {
			add(dir)
		}
		for _, sf := range kind.SupportFiles {
			add(sf)
		}
	}
	aggNames := make([]string, 0, len(p.Aggregates))
	for a := range p.Aggregates {
		aggNames = append(aggNames, a)
	}
	sort.Strings(aggNames)
	for _, a := range aggNames {
		add(p.Aggregates[a].File)
	}
	return paths
}

func describeAdapterCommandRole(p targetprofile.Profile, role string) string {
	exe := p.Host.Executable
	if exe == "" {
		exe = "<host>"
	}
	if role == "version_probe" && p.Host.VersionProbe != nil {
		return strings.TrimSpace(exe + " " + strings.Join(p.Host.VersionProbe.Argv, " "))
	}
	if check, ok := p.Checks[role]; ok {
		args := make([]string, len(check.Argv))
		subjectDisplay := "<name>"
		if check.Subject.Under != "" {
			subjectDisplay = check.Subject.Under + "/<name>"
		}
		for i, a := range check.Argv {
			if a == "{subject}" {
				args[i] = subjectDisplay
			} else {
				args[i] = a
			}
		}
		return strings.TrimSpace(exe + " " + strings.Join(args, " "))
	}
	kindNames := make([]string, 0, len(p.Kinds))
	for k := range p.Kinds {
		kindNames = append(kindNames, k)
	}
	sort.Strings(kindNames)
	for _, k := range kindNames {
		kind := p.Kinds[k]
		if kind.Deliver != "register" {
			continue
		}
		switch role {
		case "inventory":
			if len(kind.Inventory.Command) > 0 {
				return strings.TrimSpace(exe + " " + strings.Join(kind.Inventory.Command, " "))
			}
		case "register":
			if len(kind.Register) > 0 {
				return strings.TrimSpace(exe + " " + strings.Join(kind.Register, " "))
			}
		case "unregister":
			if len(kind.Unregister) > 0 {
				return strings.TrimSpace(exe + " " + strings.Join(kind.Unregister, " "))
			}
		}
	}
	return role
}

func formatSelectedResourcesSummary(byKind map[string]int) string {
	if len(byKind) == 0 {
		return "0 resources"
	}
	total := 0
	kinds := make([]string, 0, len(byKind))
	for k, n := range byKind {
		if n > 0 {
			total += n
			kinds = append(kinds, k)
		}
	}
	if total == 0 {
		return "0 resources"
	}
	sort.Strings(kinds)
	parts := make([]string, 0, len(kinds))
	for _, k := range kinds {
		n := byKind[k]
		label := k
		if n != 1 && !strings.HasSuffix(label, "s") {
			label += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, terminalSafeText(label)))
	}
	noun := "resources"
	if total == 1 {
		noun = "resource"
	}
	return fmt.Sprintf("%d %s (%s)", total, noun, strings.Join(parts, ", "))
}

func newAdapterRetireCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "retire <adapter-id-or-installation-id>",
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
		"Retire installation %s for adapter %s at %q (state %q)?\nRemove:\n%s\nCede:\n%s\n%sType yes to retire: ",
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

func newResourceVerifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify " + nameutil.PlaceKindDisplayFormat + "/<name>",
		Short: "Run the trusted verification check for an installed adapter resource",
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
	cmd.Flags().String("installation", "", "Optional trusted-root installation ID (inferred when omitted)")
	return cmd
}

func writePlaceVerificationResult(out io.Writer, kind, name string, result ownership.PlaceVerification) error {
	version := result.HostVersionStatus
	if result.HostVersion != "" {
		version = result.HostVersion + " (" + result.HostVersionStatus + ")"
	}
	_, err := fmt.Fprintf(out,
		"Verified %s/%s with check %s: %s (resource %s, adapter %s, generation %s, host version %s, evidence %s).\n",
		nameutil.FormatPlaceKindDisplay(kind), name, result.Check, result.Outcome,
		result.Binding.PackageContentDigest, result.Binding.ProfileIdentity.RevisionDigest,
		result.GenerationKey, version, result.EvidenceSource,
	)
	return err
}

func approvalDisplay(binding targetprofile.ApprovalBinding) targetApprovalDisplay {
	return targetApprovalDisplay{
		OS: binding.OS, Adapter: binding.Profile, CanonicalRoot: binding.CanonicalRoot,
		CanonicalStateRoot: binding.CanonicalStateRoot, StateRootKey: binding.StateRootKey,
		UsedOverride: binding.UsedOverride, CommandRoles: binding.CommandRoles,
		Executable: binding.Executable, NoExecution: len(binding.CommandRoles) == 0,
		InstallationID: pipeline.PlaceInstallationID(binding),
	}
}
