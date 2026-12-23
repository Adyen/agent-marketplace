package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

func HTTPSOrigin(endpoint *url.URL) (string, bool) {
	if endpoint.Scheme != "https" || endpoint.Hostname() == "" {
		return "", false
	}
	port := "443"
	if raw := endpoint.Port(); raw != "" {
		number, err := strconv.ParseUint(raw, 10, 16)
		if err != nil {
			return "", false
		}
		port = strconv.FormatUint(number, 10)
	}
	return net.JoinHostPort(strings.ToLower(endpoint.Hostname()), port), true
}

func (l McpLauncher) exactOrigin() (string, bool) {
	endpoint, err := url.Parse(l.Origin)
	if err != nil || !strings.EqualFold(l.Origin, "https://"+endpoint.Host) || strings.HasSuffix(endpoint.Host, ":") || HasInterpolation(l.Origin) {
		return "", false
	}
	return HTTPSOrigin(endpoint)
}

func HasInterpolation(value string) bool {
	return strings.ContainsAny(value, "${}")
}

func parseMcpLaunchers(n *yaml.Node) ([]McpLauncher, error) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, v4err("v4.auxiliary", "mcp_launchers", n.Line, "must be a list")
	}
	launchers := make([]McpLauncher, len(n.Content))
	for i, item := range n.Content {
		origin, command := mappingValue(item, "origin"), mappingValue(item, "command")
		if len(item.Content) != 4 || origin == nil || command == nil ||
			origin.Kind != yaml.ScalarNode || origin.Tag != "!!str" ||
			command.Kind != yaml.ScalarNode || command.Tag != "!!str" {
			return nil, v4err("v4.auxiliary", fmt.Sprintf("mcp_launchers[%d]", i), item.Line, "expected exactly two string fields: origin and command")
		}
		launchers[i] = McpLauncher{Origin: origin.Value, Command: command.Value}
	}
	return launchers, validateMcpLaunchers(launchers)
}

func validateMcpLaunchers(launchers []McpLauncher) error {
	seen := make(map[string]bool, len(launchers))
	for i, launcher := range launchers {
		path := fmt.Sprintf("mcp_launchers[%d]", i)
		origin, ok := launcher.exactOrigin()
		if !ok {
			return v4err("v4.auxiliary", path+".origin", 0, "must be an https origin without a path, query, fragment, or user information")
		}
		if seen[origin] {
			return v4err("v4.auxiliary", path+".origin", 0, "origin is already declared by another launcher")
		}
		seen[origin] = true
		if launcher.Command == "" || strings.ContainsFunc(launcher.Command, unicode.IsSpace) || HasInterpolation(launcher.Command) {
			return v4err("v4.auxiliary", path+".command", 0, "must be one executable without whitespace or interpolation")
		}
	}
	return nil
}
