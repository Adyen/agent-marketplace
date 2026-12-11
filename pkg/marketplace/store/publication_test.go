package store_test

import (
	"encoding/json"
	"fmt"
)

func publicationSnapshot(generation, policy int64, paused, withdrawn, retired bool) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"version":1,"policy_revision":%d,"registries":[{"id":"registry","slug":"registry","origin":"https://example.test/registry.git","ref":"main","acquisition":"index-only","generation":%d,"lifecycle":"active","paused":%t,"withdrawn":%t,"retired":%t}]}`, policy, generation, paused, withdrawn, retired))
}
