package targetprofile

import "testing"

func TestRegisterIdentityFormatsAndDuplicateKeys(t *testing.T) {
	files := []PackageFile{{
		SourcePath: "herdr-plugin.toml",
		Bytes:      []byte("[plugin]\nid = \"herdr.example\"\n"),
	}}
	id, err := ParseRegisterIdentity(IdentitySource{
		File: "herdr-plugin.toml", Format: "toml", Field: "plugin.id",
	}, files)
	if err != nil || id != "herdr.example" {
		t.Fatalf("TOML register identity = %q, %v", id, err)
	}

	_, err = ParseRegisterIdentity(IdentitySource{
		File: "registration.json", Format: "json", Field: "id",
	}, []PackageFile{{
		SourcePath: "registration.json", Bytes: []byte(`{"id":"first","id":"second"}`),
	}})
	if err == nil {
		t.Fatal("duplicate JSON identity keys were accepted")
	}
}

func TestRegisterInventoryRejectsDuplicateJSONKeys(t *testing.T) {
	valid, err := ParseRegisterInventory(Inventory{
		Items: "items", ID: "id", Path: "path",
	}, []byte(`{"items":[{"id":"sample","path":"/plugins/sample"}]}`))
	if err != nil || len(valid) != 1 || valid[0] != (InventoryEntry{ID: "sample", Path: "/plugins/sample"}) {
		t.Fatalf("valid register inventory = %#v, %v", valid, err)
	}
	_, err = ParseRegisterInventory(Inventory{
		Items: "items", ID: "id", Path: "path",
	}, []byte(`{"items":[{"id":"sample","id":"other","path":"/plugins/sample"}]}`))
	if err == nil {
		t.Fatal("duplicate JSON inventory keys were accepted")
	}
}
