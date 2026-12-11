package harnesscompile

import (
	"fmt"
	"testing/fstest"
)

func codexLiteralFixture(value string) fstest.MapFS {
	return fstest.MapFS{".codex/config.toml": {Data: []byte(fmt.Sprintf("[mcp_servers.fixture]\nurl = 'https://example.invalid/mcp'\n[mcp_servers.fixture.http_headers]\nX-Literal = %q\n", value))}}
}
