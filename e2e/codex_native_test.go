//go:build !windows

package e2e_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func newCodexEnv(t *testing.T) *Env {
	t.Helper()
	env := newEnv(t)
	env.InitGitRepo()
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(env.home, ".local", "state"))
	return env
}

func mcpRegistry(env *Env, repo, name, command string) string {
	env.t.Helper()
	return env.CreateBareRepo(repo, RegistryFilesEx(nil, nil, nil, []MCPServer{{Name: name, Command: command}}))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func assertRepairResult(t *testing.T, result ExecResult, wantExit int, contains ...string) {
	t.Helper()
	if result.ExitCode != wantExit {
		t.Fatalf("repair exit=%d, want %d:\n%s", result.ExitCode, wantExit, result.Combined)
	}
	for _, want := range contains {
		if !strings.Contains(result.Combined, want) {
			t.Fatalf("repair output missing %q:\n%s", want, result.Combined)
		}
	}
}

func runAMInTTY(t *testing.T, env *Env, command, option, prompt, answer string) ExecResult {
	t.Helper()
	return runAMInTTYAtPrompt(t, env, command, option, prompt, answer, nil)
}

// runAMInTTYAtPrompt is runAMInTTY with atPrompt called while the command is
// blocked at its prompt, before the answer is written.
func runAMInTTYAtPrompt(t *testing.T, env *Env, command, option, prompt, answer string, atPrompt func()) ExecResult {
	t.Helper()
	scriptPath, err := exec.LookPath("script")
	if err != nil {
		t.Fatalf("interactive E2E requires the system 'script' utility: %v", err)
	}
	tmp := t.TempDir()
	wrapper := filepath.Join(tmp, "agent-marketplace-tty")
	stdoutPath := filepath.Join(tmp, "stdout")
	stderrPath := filepath.Join(tmp, "stderr")
	const wrapperBody = `#!/bin/sh
if [ -n "$AM_E2E_OPTION" ]; then
  exec "$AM_E2E_BINARY" "$AM_E2E_COMMAND" "$AM_E2E_OPTION" >"$AM_E2E_STDOUT" 2>"$AM_E2E_STDERR"
fi
exec "$AM_E2E_BINARY" "$AM_E2E_COMMAND" >"$AM_E2E_STDOUT" 2>"$AM_E2E_STDERR"
`
	if err := os.WriteFile(wrapper, []byte(wrapperBody), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	args := []string{"-q", "/dev/null", wrapper}
	commandEnv := env.subprocessEnv()
	if codexHome := os.Getenv("CODEX_HOME"); codexHome != "" {
		commandEnv = subprocessEnvWithOverrides(commandEnv, map[string]string{"CODEX_HOME": codexHome})
	}
	commandEnv = append(commandEnv,
		"AM_E2E_BINARY="+env.binary,
		"AM_E2E_COMMAND="+command,
		"AM_E2E_OPTION="+option,
		"AM_E2E_STDOUT="+stdoutPath,
		"AM_E2E_STDERR="+stderrPath,
		"AGENT_MARKETPLACE_NO_TUI=1",
	)
	if runtime.GOOS != "darwin" {
		help, _ := exec.Command(scriptPath, "--help").CombinedOutput()
		if strings.Contains(string(help), "-c") {
			// util-linux accepts a command path with -c; the wrapper path comes
			// from t.TempDir and contains no user-controlled text.
			args = []string{"-q", "-e", "-c", wrapper, "/dev/null"}
		} else {
			// BusyBox script has no -c flag and launches $SHELL.
			args = []string{"-q", "/dev/null"}
			commandEnv = append(commandEnv, "SHELL="+wrapper)
			answer += "exit\n"
		}
	}
	cmd := exec.CommandContext(ctx, scriptPath, args...)
	cmd.Dir = env.workspace
	cmd.Env = commandEnv
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s in TTY: %v", command, err)
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err = <-wait:
			t.Fatalf("%s exited before prompting: %v (script stdout: %q; script stderr: %q)", command, err, stdout.String(), stderr.String())
		case <-ctx.Done():
			t.Fatalf("%s did not prompt before timeout: %v (script stdout: %q; script stderr: %q)", command, ctx.Err(), stdout.String(), stderr.String())
		case <-ticker.C:
			output, readErr := os.ReadFile(stdoutPath)
			if readErr == nil && strings.Contains(string(output), prompt) {
				goto prompted
			}
		}
	}

prompted:
	if atPrompt != nil {
		atPrompt()
	}
	if _, err := stdin.Write([]byte(answer)); err != nil {
		t.Fatalf("answer %s prompt: %v", command, err)
	}
	err = <-wait
	cliStdout, readStdoutErr := os.ReadFile(stdoutPath)
	cliStderr, readStderrErr := os.ReadFile(stderrPath)
	if readStdoutErr != nil || readStderrErr != nil {
		t.Fatalf("PTY wrapper did not capture CLI output (stdout: %v; stderr: %v; script stdout: %q; script stderr: %q)",
			readStdoutErr, readStderrErr, stdout.String(), stderr.String())
	}
	result := ExecResult{Stdout: string(cliStdout), Stderr: string(cliStderr), Combined: string(cliStdout) + string(cliStderr)}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("run %s in TTY: %v", command, err)
		}
	}
	return result
}
