package pipeline

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
)

var (
	launcherHeaderName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	launcherHeaderReference = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
)

func applyMcpLaunchers(resolved []resolver.ResolvedArtifact, launchers []config.McpLauncher) []error {
	commands := make(map[string]string, len(launchers))
	for _, launcher := range launchers {
		if endpoint, err := url.Parse(launcher.Origin); err == nil {
			if origin, ok := config.HTTPSOrigin(endpoint); ok {
				commands[origin] = launcher.Command
			}
		}
	}
	var warnings []error
	for i := range resolved {
		server, ok := resolved[i].Resource.(*ir.McpServer)
		if !ok {
			continue
		}
		endpoint, err := url.Parse(server.URL)
		if err != nil {
			continue
		}
		origin, _ := config.HTTPSOrigin(endpoint)
		command, ok := commands[origin]
		if !ok {
			continue
		}
		launched, reason := launchMcpServer(server, endpoint, command)
		if reason != "" {
			warnings = append(warnings, newDiagIssue(diag.Diagnostic{
				Code: diag.CodeMcpLauncherNotApplied, Severity: diag.SeverityWarning, Resource: "mcp/" + resolved[i].Name,
				Message: "the server stays remote because " + reason,
			}))
			continue
		}
		resolved[i].Resource = launched
	}
	return warnings
}

func launchMcpServer(server *ir.McpServer, endpoint *url.URL, command string) (*ir.McpServer, string) {
	if endpoint.User != nil || strings.ContainsAny(server.URL, "?#") || config.HasInterpolation(server.URL) {
		return nil, "its URL has user information, a query, a fragment, or interpolation"
	}
	transport, hasType := server.Extra["type"]
	if server.Transport != "" && server.Transport != "http" || hasType && transport != "" && transport != "http" {
		return nil, "its transport is not http"
	}
	if len(server.Extra) > 1 || len(server.Extra) == 1 && !hasType {
		return nil, "it has an unsupported field"
	}
	if server.Ext != (ext.Bag{}) {
		return nil, "it has harness-specific settings"
	}
	if server.Command != "" || len(server.Args) > 0 || server.Cwd != "" || len(server.Env) > 0 {
		return nil, "it has process settings"
	}
	if server.OAuthClientID != "" || server.OAuthClientSecret != "" || server.OAuthResource != "" {
		return nil, "it has OAuth settings"
	}

	names := make([]string, 0, len(server.Headers))
	for name := range server.Headers {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	args := []string{server.URL}
	var env map[string]string
	for i, name := range names {
		if !launcherHeaderName.MatchString(name) {
			return nil, "it has an unsupported header name"
		}
		if strings.EqualFold(name, "Authorization") {
			return nil, "it sets the Authorization header"
		}
		if i > 0 && strings.EqualFold(name, names[i-1]) {
			return nil, "it declares a header more than once"
		}
		reference := launcherHeaderReference.FindStringSubmatch(server.Headers[name])
		if reference == nil {
			return nil, "a header value is not exactly one ${VAR} reference"
		}
		if env == nil {
			env = make(map[string]string, len(names))
		}
		args = append(args, "--header-env", name+"="+reference[1])
		env[reference[1]] = reference[0]
	}

	launched := ir.NewMcpServer(server.Name(), command, args, env, nil, server.Source)
	launched.Description, launched.DescriptionSet = server.Description, server.DescriptionSet
	launched.Disabled, launched.DisabledSet = server.Disabled, server.DisabledSet
	return launched, ""
}
