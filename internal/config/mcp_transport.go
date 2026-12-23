package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const mcpServerArgument = "{server}"

var (
	mcpPathPattern = regexp.MustCompile(`^/(?:[A-Za-z0-9_-]+/)*\{server\}(?:/[A-Za-z0-9_-]+)*$`)
	mcpServerID    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	mcpCommandName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	mcpCommandPath = regexp.MustCompile(`^/(?:[A-Za-z0-9_. -]+/)*[A-Za-z0-9_][A-Za-z0-9_. -]*$`)
	mcpHost        = regexp.MustCompile(`^[a-zA-Z0-9_-]+(?:\.[a-zA-Z0-9_-]+)*\.?$`)
)

type MCPTransportOverride struct {
	Match struct {
		Transport string
		Origin    string
		Path      string
	}
	Use struct {
		Transport string
		Command   string
		Args      []string
	}
}

func mcpOrigin(u *url.URL) string {
	if u == nil || u.Scheme != "https" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return ""
		}
		host = ip.String()
	} else if !mcpHost.MatchString(host) {
		return ""
	}
	port := "443"
	if raw := u.Port(); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 {
			return ""
		}
		port = strconv.FormatUint(n, 10)
	}
	return "https://" + net.JoinHostPort(strings.ToLower(host), port)
}

func (r *MCPTransportOverride) validate(node *yaml.Node, index int) error {
	invalid := func(field, reason string) error {
		return v4err("v4.mcp-transport", fmt.Sprintf("mcp_transport_overrides[%d].%s", index, field), node.Line, "%s", reason)
	}
	if r.Match.Transport != "http" || r.Use.Transport != "stdio" {
		return invalid("transport", "only http to stdio is supported")
	}
	origin, err := url.Parse(r.Match.Origin)
	canonical := mcpOrigin(origin)
	if err != nil || canonical == "" || !strings.EqualFold(r.Match.Origin, "https://"+origin.Host) {
		return invalid("match.origin", "expected an HTTPS origin without credentials, path, query or fragment")
	}
	r.Match.Origin = canonical
	if !mcpPathPattern.MatchString(r.Match.Path) {
		return invalid("match.path", "expected a literal path with one {server} segment")
	}
	use := mappingValue(node, "use")
	command := mappingValue(use, "command")
	validCommand := mcpCommandName.MatchString(r.Use.Command) || mcpCommandPath.MatchString(r.Use.Command)
	if command == nil || command.Tag != "!!str" || !validCommand {
		return invalid("use.command", "expected an executable name or absolute path")
	}
	args := mappingValue(use, "args")
	if args == nil || args.Kind != yaml.SequenceNode {
		return invalid("use.args", "expected a list of arguments")
	}
	captures := 0
	for _, arg := range args.Content {
		if arg.Tag != "!!str" || strings.ContainsAny(arg.Value, "\x00\r\n") {
			return invalid("use.args", "expected string arguments")
		}
		if arg.Value == mcpServerArgument {
			captures++
		} else if strings.ContainsAny(arg.Value, "{}") {
			return invalid("use.args", "placeholders must be whole arguments")
		}
	}
	if captures != 1 {
		return invalid("use.args", "expected exactly one {server} argument")
	}
	return nil
}

func MCPStdioFor(rules []MCPTransportOverride, endpoint string) (string, []string, bool) {
	u, err := url.Parse(endpoint)
	if err != nil || strings.ContainsAny(endpoint, "?#%") {
		return "", nil, false
	}
	origin := mcpOrigin(u)
	path := strings.TrimSuffix(u.Path, "/")
	for _, rule := range rules {
		if origin == "" || origin != rule.Match.Origin {
			continue
		}
		prefix, suffix, _ := strings.Cut(rule.Match.Path, mcpServerArgument)
		rest, ok := strings.CutPrefix(path, prefix)
		if !ok {
			continue
		}
		id, ok := strings.CutSuffix(rest, suffix)
		if !ok || !mcpServerID.MatchString(id) {
			continue
		}
		position := slices.Index(rule.Use.Args, mcpServerArgument)
		if position < 0 {
			return "", nil, false
		}
		args := slices.Clone(rule.Use.Args)
		args[position] = id
		return rule.Use.Command, args, true
	}
	return "", nil, false
}
