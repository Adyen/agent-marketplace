package marketplace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"io"
	"strings"
	"testing"
)

func tamperCanonicalArchiveDigest(t *testing.T, raw []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	tarWriter := tar.NewWriter(writer)
	tr := tar.NewReader(reader)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if header.Name == hccartifact.CanonicalManifestPath {
			var manifest map[string]any
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			manifest["archive_digest"] = "sha256:" + strings.Repeat("d", 64)
			data, err = json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			header.Size = int64(len(data))
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
