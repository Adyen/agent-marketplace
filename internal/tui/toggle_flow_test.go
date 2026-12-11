package tui

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/session"
	"os"
	"testing"
)

const v4Header = `apiVersion: agent-marketplace/v4
harnesses:
  - factory
`

const repoV4Header = `apiVersion: agent-marketplace/v4
`

func newMockGlobalConfig() (*config.Config, error) {
	return &config.Config{
		APIVersion: config.APIVersionV4,
		Harnesses:  []string{"factory"},
	}, nil
}

func swapLoadGlobalConfig(fn func() (*config.Config, error)) func() {
	prev := session.LoadGlobalConfig
	session.LoadGlobalConfig = fn
	return func() {
		session.LoadGlobalConfig = prev
	}
}

func swapLoadRepoConfig(fn func() (*config.Config, error)) func() {
	prev := session.LoadRepoConfig
	session.LoadRepoConfig = fn
	return func() {
		session.LoadRepoConfig = prev
	}
}

func swapLoadLocalConfig(fn func() (*config.LocalConfig, error)) func() {
	prev := session.LoadLocalConfig
	session.LoadLocalConfig = func(string) (*config.LocalConfig, error) { return fn() }
	return func() {
		session.LoadLocalConfig = prev
	}
}

func swapLoadOrgConfig(fn func() (*config.Config, error)) func() {
	prev := session.LoadOrgConfig
	session.LoadOrgConfig = fn
	return func() {
		session.LoadOrgConfig = prev
	}
}

func mustWriteFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o644); err != nil {
		t.Fatalf("write file %q: %v", path, err)
	}
}
