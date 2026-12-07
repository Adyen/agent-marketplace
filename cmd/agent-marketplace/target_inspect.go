package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/Adyen/agent-marketplace/internal/pipeline"
)

func skipTargetInspectionStartup(cmd *cobra.Command, _ []string) error {
	debug, _ := cmd.Flags().GetBool("debug")
	if !debug {
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	}
	return nil
}

func newAdapterListCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:               "list",
		Short:             "List available adapters",
		Args:              cobra.NoArgs,
		PersistentPreRunE: skipTargetInspectionStartup,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ws, err := discoverSyncWorkspace()
			if err != nil {
				return err
			}
			profiles, err := pipeline.InspectPlaceProfiles(cmd.Context(), ws, "")
			if err != nil {
				return err
			}
			if jsonOutput {
				return writeTargetJSON(cmd.OutOrStdout(), profiles)
			}
			return writeTargetProfileTable(cmd, profiles)
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print adapters as JSON")
	return cmd
}

func newAdapterShowCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:               "show <adapter-id>",
		Short:             "Show an adapter definition",
		Args:              cobra.ExactArgs(1),
		PersistentPreRunE: skipTargetInspectionStartup,
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == "" {
				return errors.New("target.profile.not-found: no matching adapter was found for an empty adapter ID")
			}
			ws, err := discoverSyncWorkspace()
			if err != nil {
				return err
			}
			profiles, err := pipeline.InspectPlaceProfiles(cmd.Context(), ws, args[0])
			if err != nil {
				return err
			}
			if jsonOutput {
				return writeTargetJSON(cmd.OutOrStdout(), profiles[0])
			}
			return writeTargetProfileDetails(cmd, profiles[0])
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print the adapter definition as JSON")
	return cmd
}

func writeTargetProfileTable(cmd *cobra.Command, profiles []pipeline.PlaceProfileInspection) error {
	writer := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(writer, "ADAPTER\tSOURCE\tREVISION\tRESOURCES\tSTATUS"); err != nil {
		return err
	}
	for _, profile := range profiles {
		if _, err := fmt.Fprintf(writer, "%s\t%s\t%s\t%d\t%s\n",
			terminalSafeText(profile.TargetID), terminalSafeText(profile.SourceID),
			terminalSafeText(profile.RevisionDigest), profile.SelectedCount,
			terminalSafeText(targetProfileStatus(profile))); err != nil {
			return err
		}
	}
	return writer.Flush()
}

func targetProfileStatus(profile pipeline.PlaceProfileInspection) string {
	if profile.Enabled {
		return "enabled, " + profile.Approval
	}
	return profile.Approval
}

func writeTargetProfileDetails(cmd *cobra.Command, inspection pipeline.PlaceProfileInspection) error {
	profile, err := yaml.Marshal(inspection.Profile)
	if err != nil {
		return fmt.Errorf("encode adapter: %w", err)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(),
		"Adapter: %s\nSource: %s\nRevision: %s\nStatus: %s\n",
		terminalSafeText(inspection.TargetID), terminalSafeText(inspection.SourceID),
		terminalSafeText(inspection.RevisionDigest), terminalSafeText(targetProfileStatus(inspection))); err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSuffix(string(profile), "\n"), "\n")
	for i, line := range lines {
		lines[i] = terminalSafeText(line)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), strings.Join(lines, "\n")); err != nil {
		return err
	}
	return nil
}
