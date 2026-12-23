package targetprofile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

var registrationIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type InventoryEntry struct {
	ID   string
	Path string
}

func ValidateRegistrationID(value string) error {
	if !registrationIDPattern.MatchString(value) {
		return fmt.Errorf("target.register.identity-invalid: invalid registration ID")
	}
	return nil
}

func InstallationID(targetID, canonicalRoot, canonicalStateRoot string) string {
	sum := sha256.Sum256([]byte("agent-marketplace/place-installation/v1\x00" +
		targetID + "\x00" + canonicalRoot + "\x00" + canonicalStateRoot))
	return hex.EncodeToString(sum[:])
}

func ParseRegisterIdentity(source IdentitySource, files []PackageFile) (string, error) {
	for _, file := range files {
		if file.SourcePath != source.File {
			continue
		}
		var value any
		var err error
		switch source.Format {
		case "json":
			err = json.Unmarshal(file.Bytes, &value)
		case "yaml":
			err = yaml.NewDecoder(bytes.NewReader(file.Bytes)).Decode(&value)
		case "toml":
			err = toml.Unmarshal(file.Bytes, &value)
		default:
			return "", fmt.Errorf("target.register.identity-invalid: unsupported identity format")
		}
		if err != nil {
			return "", fmt.Errorf("target.register.identity-invalid: decode package identity: %w", err)
		}
		raw, ok := registerField(value, source.Field)
		if !ok {
			return "", fmt.Errorf("target.register.identity-invalid: package identity field is missing")
		}
		id, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("target.register.identity-invalid: package identity field must be a string")
		}
		if err := ValidateRegistrationID(id); err != nil {
			return "", err
		}
		return id, nil
	}
	return "", fmt.Errorf("target.register.identity-invalid: package identity file is missing")
}

func ParseRegisterInventory(mapping Inventory, data []byte) ([]InventoryEntry, error) {
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("target.register.inventory-invalid: decode host inventory: %w", err)
	}
	items, ok := registerField(document, mapping.Items)
	if !ok {
		return nil, fmt.Errorf("target.register.inventory-invalid: inventory items field is missing")
	}
	list, ok := items.([]any)
	if !ok {
		return nil, fmt.Errorf("target.register.inventory-invalid: inventory items field must be an array")
	}
	entries := make([]InventoryEntry, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		idValue, idOK := registerField(item, mapping.ID)
		pathValue, pathOK := registerField(item, mapping.Path)
		id, idString := idValue.(string)
		path, pathString := pathValue.(string)
		if !idOK || !pathOK || !idString || !pathString {
			return nil, fmt.Errorf("target.register.inventory-invalid: inventory entry has invalid identity fields")
		}
		if err := ValidateRegistrationID(id); err != nil {
			return nil, fmt.Errorf("target.register.inventory-invalid: %w", err)
		}
		if seen[id] {
			return nil, fmt.Errorf("target.register.inventory-invalid: duplicate registration ID")
		}
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !utf8.ValidString(path) ||
			strings.ContainsFunc(path, unicode.IsControl) {
			return nil, fmt.Errorf("target.register.inventory-invalid: registration path is not canonical and absolute")
		}
		seen[id] = true
		entries = append(entries, InventoryEntry{ID: id, Path: path})
	}
	return entries, nil
}

func registerField(value any, field string) (any, bool) {
	current := value
	for _, name := range strings.Split(field, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[name]
		if !ok {
			return nil, false
		}
	}
	return current, true
}
