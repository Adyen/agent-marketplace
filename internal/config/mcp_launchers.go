package config

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"
)

func HTTPSOrigin(endpoint *url.URL) (string, bool) {
	if endpoint.Scheme != "https" || endpoint.Hostname() == "" {
		return "", false
	}
	port := endpoint.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(strings.ToLower(endpoint.Hostname()), port), true
}

func (l McpLauncher) exactOrigin() (string, bool) {
	endpoint, err := url.Parse(l.Origin)
	if err != nil || l.Origin != "https://"+endpoint.Host || strings.HasSuffix(endpoint.Host, ":") || HasInterpolation(l.Origin) {
		return "", false
	}
	return HTTPSOrigin(endpoint)
}

func HasInterpolation(value string) bool {
	return strings.ContainsAny(value, "${}")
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
