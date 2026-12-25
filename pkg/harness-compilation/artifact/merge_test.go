package artifact

import (
	"encoding/json"
	"testing"
)

// spec: harness-compilation/sync-keeps-a-locally-disabled-managed-server-disabled
func TestMergeWithExistingJSONPreservesManagedMCPDisabledState(t *testing.T) {
	const existing = `{"mcpServers":{"shared":{"_managed_by":"agent-marketplace","command":"node","disabled":true}}}`
	const desired = `{"mcpServers":{"shared":{"command":"node","disabled":false}}}`

	merged, _, err := MergeWithExistingJSON([]byte(existing), []byte(desired), "_managed_by", "agent-marketplace")
	if err != nil {
		t.Fatal(err)
	}

	var document struct {
		MCPServers map[string]struct {
			Disabled bool `json:"disabled"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(merged, &document); err != nil {
		t.Fatal(err)
	}
	if !document.MCPServers["shared"].Disabled {
		t.Fatalf("disabled state was overwritten: %s", merged)
	}

	const changedDesired = `{"mcpServers":{"shared":{"command":"updated","disabled":false}}}`
	merged, _, err = MergeWithExistingJSON([]byte(existing), []byte(changedDesired), "_managed_by", "agent-marketplace")
	if err != nil {
		t.Fatal(err)
	}
	var updated struct {
		MCPServers map[string]struct {
			Command  string `json:"command"`
			Disabled bool   `json:"disabled"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(merged, &updated); err != nil {
		t.Fatal(err)
	}
	server := updated.MCPServers["shared"]
	if server.Command != "updated" || !server.Disabled {
		t.Fatalf("managed update = %+v, want updated command and retained disabled state", server)
	}

	const firstInstall = `{"mcpServers":{"new":{"command":"node","disabled":false}}}`
	merged, _, err = MergeWithExistingJSON(nil, []byte(firstInstall), "_managed_by", "agent-marketplace")
	if err != nil {
		t.Fatal(err)
	}
	var initial struct {
		MCPServers map[string]struct {
			Disabled *bool `json:"disabled"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(merged, &initial); err != nil {
		t.Fatal(err)
	}
	installed, ok := initial.MCPServers["new"]
	if !ok || installed.Disabled == nil || *installed.Disabled {
		t.Fatalf("first install must keep the selected disabled:false: %s", merged)
	}
}
