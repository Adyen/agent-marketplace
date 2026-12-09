package ownership

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"testing"
)

const fakeCommand = "/usr/local/bin/leak-me --token=NOT-A-REAL-SECRET-c0ffee"

func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err == nil {
		return true
	}
	if os.IsNotExist(err) {
		return false
	}
	t.Fatal(err)
	return false
}

func readFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	return string(data), err
}

func aggregateFromDisk(abs string) (map[string]string, []byte, error) {
	raw, err := os.ReadFile(abs)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, nil, err
		}
		return map[string]string{}, nil, nil
	}
	current := map[string]string{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &current); err != nil {
			return nil, nil, fmt.Errorf("aggregate at %s is not the object this fixture writes: %w", abs, err)
		}
	}
	return current, raw, nil
}

func aggregateValue(key string) string { return "value-" + key }

func aggregateEntries(content map[string]string) []Entry {
	keys := make([]string, 0, len(content))
	for k := range content {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	entries := make([]Entry, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, mcpEntry(k, "resource-"+k, content[k]))
	}
	return entries
}

func applyAddingKey(st *Store, rel, abs, key string) (Result, error) {
	body := func() (Result, error) {
		content, raw, err := aggregateFromDisk(abs)
		if err != nil {
			return Result{}, err
		}
		content[key] = aggregateValue(key)
		next, err := json.MarshalIndent(content, "", "  ")
		if err != nil {
			return Result{}, err
		}
		next = append(next, '\n')
		proof, _ := st.Proof(rel)
		gen, priorDigest := proof.Generation(), ""
		if raw != nil {
			priorDigest = Digest(raw)
		}
		return st.Apply(Mutation{
			Rel:                   rel,
			AbsFile:               abs,
			NextBytes:             next,
			Entries:               aggregateEntries(content),
			Reason:                ReasonSync,
			ExpectPriorGeneration: gen,
			ExpectPriorDigest:     priorDigest,
		})
	}
	if st.HoldsLock() {
		return body()
	}
	var result Result
	err := st.WithWriteSession("apply", func() error {
		var applyErr error
		result, applyErr = body()
		return applyErr
	})
	return result, err
}

func recordDescribesFile(st *Store, rel, abs string) error {
	content, raw, err := aggregateFromDisk(abs)
	if err != nil {
		return err
	}
	proof, err := st.Proof(rel)
	if err != nil {
		return fmt.Errorf("proof: %w", err)
	}
	if got, want := proof.ContentDigest(), Digest(raw); got != want {
		return fmt.Errorf("the record describes content %s but the live file is %s", got, want)
	}
	if got, want := proof.OwnedCount(), len(content); got != want {
		return fmt.Errorf("the record claims %d owned entries, the file has %d", got, want)
	}
	for key, value := range content {
		id := mcpEntry(key, "resource-"+key, value).ID()
		if status := proof.Classify(id, Digest([]byte(value))); status != StatusOwnedClean {
			return fmt.Errorf("entry %q classifies %s, so the next sync would treat a committed write as drift", key, status)
		}
	}
	journal, err := st.ReadJournal()
	if err != nil {
		return fmt.Errorf("read journal: %w", err)
	}
	if journal != nil {
		return fmt.Errorf("a completed generation left an in-flight journal for %s", journal.File)
	}
	return nil
}
