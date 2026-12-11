package pipeline

import (
	"os"
	"testing"
	"time"
)

func layerFreezeFile(t *testing.T, path string) (data []byte, stat os.FileInfo) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	frozen := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, frozen, frozen); err != nil {
		t.Fatal(err)
	}
	stat, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return data, stat
}

func layerAssertFileUnchanged(t *testing.T, path string, data []byte, before os.FileInfo) {
	t.Helper()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(data) || stat.Mode() != before.Mode() || !stat.ModTime().Equal(before.ModTime()) {
		t.Fatalf("%s changed: mode %o->%o mtime %v->%v", path, before.Mode(), stat.Mode(), before.ModTime(), stat.ModTime())
	}
}
