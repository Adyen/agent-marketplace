package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

type marketplaceBehaviorFixture struct {
	*marketplaceTarget
}

func newMarketplaceBehaviorFixture(t *testing.T, files map[string]string) *marketplaceBehaviorFixture {
	t.Helper()
	env := newEnv(t)
	env.InitGitRepo()
	gitServer := newGitHTTPServer(t, env.repos)
	t.Cleanup(gitServer.Close)
	return &marketplaceBehaviorFixture{marketplaceTarget: newMarketplaceTarget(
		t,
		env,
		"marketplace-behavior",
		RegistryDef{Files: files},
		gitServer.URL,
		"behavior-marketplace",
		"behavior-source",
		t.TempDir(),
	)}
}

func marketplaceBehaviorFiles(body string, collection bool) map[string]string {
	files := RegistryFilesEx(
		[]Skill{{Name: "skill-one", Description: "Behavior skill"}},
		[]Command{{Name: "command-one", Description: "Behavior command", Command: "echo behavior"}},
		nil,
		nil,
	)
	files["skills/skill-one/SKILL.md"] = "---\nname: skill-one\ndescription: Behavior skill\nlicense: MIT\n---\n" + body + "\n"
	if collection {
		files["collections/behavior-bundle/COLLECTION.yaml"] = `name: behavior-bundle
version: "1.0"
description: Behavior collection
resources:
  - name: skill-one
    kind: skill
  - name: command-one
    kind: command
`
	}
	return files
}

func (f *marketplaceBehaviorFixture) newConsumer(t *testing.T, endpoint string) *Env {
	t.Helper()
	consumer := newEnv(t)
	consumer.InitGitRepo()
	consumer.WriteGlobalConfig("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	consumer.WriteRepoConfig(fmt.Sprintf("apiVersion: agent-marketplace/v4\nsources: {behavior: {marketplace: %q}}\n", endpoint))
	return consumer
}

func (f *marketplaceBehaviorFixture) resourceDigest(t *testing.T, kind, name string) string {
	t.Helper()
	response := getPublicGateResponse(t, f.server.URL+"/api/v1/resources/behavior-source/"+kind+"/"+name)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("resource %s/%s status = %d", kind, name, response.StatusCode)
	}
	var revision struct {
		ContentDigest string `json:"content_digest"`
	}
	if err := json.NewDecoder(response.Body).Decode(&revision); err != nil {
		t.Fatal(err)
	}
	return revision.ContentDigest
}

func (m *marketplaceTarget) mutateSource(t *testing.T, path, content string) {
	t.Helper()
	pushRegistryFiles(t, m.bareURL, map[string]string{path: content})
}

