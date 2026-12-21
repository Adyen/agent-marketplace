package e2e_test

import (
	"context"
	"flag"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var (
	hostedV5Assets = flag.String("hosted-v5-assets", "", "directory containing the pinned v5 Linux arm64 release assets")
	hostedV5Image  = flag.String("hosted-v5-image", "", "local Docker image with git for the hosted v5 compatibility test")
)

// spec: marketplace-api/released-v5-clients-retain-hosted-access
func TestReleasedV5HostedPluginCompatibility(t *testing.T) {
	if *hostedV5Assets == "" || *hostedV5Image == "" {
		t.Skip("pass -hosted-v5-assets and -hosted-v5-image to run released v5 clients")
	}
	env := newEnv(t)
	git := newGitHTTPServer(t, env.repos)
	t.Cleanup(git.Close)
	target := newMarketplaceTarget(t, env, "awesome-ai", hostedFactoryFixture(), git.URL, "hub", "awesome-ai", filepath.Join(env.workspace, "server"))

	for _, release := range []struct{ version, digest string }{
		{"v5.0.0", "b3c41045ed4847379c0c0a0bdd99bb47ecefbc5519a9c9bd03f05d00956fc3ae"},
		{"v5.2.0", "7ca76097a4691a08941238fb7e4d07a8a3b03128a8de32eef3738b64c3b745da"},
	} {
		t.Run(release.version, func(t *testing.T) {
			path := filepath.Join(*hostedV5Assets, "agent-marketplace-"+release.version+"-linux-arm64")
			binary, arch := verifiedExecutablePath(t, path, map[string]string{release.digest: "arm64"})
			endpoint := target.server.URL
			network := "host"
			if runtime.GOOS == "darwin" {
				endpoint = strings.Replace(endpoint, "127.0.0.1", "host.docker.internal", 1)
				network = "bridge"
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			const journey = `
mkdir -p "$HOME" /tmp/work/.agents
cp /release /tmp/am
chmod +x /tmp/am
cd /tmp/work
git init -q
cat > .agents/config.yaml <<EOF
apiVersion: agent-marketplace/v4
harnesses: [factory]
sources: {marketplace: {marketplace: '$ENDPOINT'}}
EOF
/tmp/am search golden-path --limit 1 > /tmp/search.txt
cat /tmp/search.txt
grep -Eq '"awesome-ai"[[:space:]]+"skill"[[:space:]]+"golden-path"' /tmp/search.txt
/tmp/am install marketplace:awesome-ai/skill/golden-path --scope repo --yes
grep -F 'Independent skill' .factory/skills/golden-path/SKILL.md
`
			cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--pull=never", "--read-only",
				"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--platform", "linux/"+arch,
				"--network", network, "--tmpfs", "/tmp:exec", "--mount", "type=bind,src="+binary+",dst=/release,readonly",
				"--env", "ENDPOINT="+endpoint, "--env", "HOME=/tmp/home", "--env", "AGENT_MARKETPLACE_LOG_ENABLED=false",
				"--env", "AGENT_MARKETPLACE_NO_TUI=1", "--entrypoint", "/bin/sh", *hostedV5Image, "-ec", journey)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("released %s search and install: %v\n%s", release.version, err, output)
			}
		})
	}
}
