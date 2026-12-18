package yamlfm

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func ValidatePath(scope, path string) error {
	if strings.Contains(path, "..") {
		return fmt.Errorf("%s: path traversal rejected: %q", scope, path)
	}
	return nil
}

func ValidateKebabName(scope, name string) error {
	if name == "" {
		return fmt.Errorf("%s: name must not be empty", scope)
	}
	if name[0] < 'a' || name[0] > 'z' {
		return fmt.Errorf("%s: name %q must start with a lowercase letter", scope, name)
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-':
		default:
			return fmt.Errorf("%s: name %q must be kebab-case (lowercase letters, digits, hyphens only)", scope, name)
		}
	}
	return nil
}

func FactoryDroidTools(value any) (tools []string, category string, err error) {
	if value == "read-only" {
		return nil, "read-only", nil
	}
	tools, err = ToStringSlice(value)
	return tools, "", err
}

func ToStringSlice(v any) ([]string, error) {
	switch value := v.(type) {
	case string:
		return []string{value}, nil
	case []string:
		return value, nil
	case []any:
		result := make([]string, len(value))
		for i, item := range value {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("list item %d has unsupported type %T", i, item)
			}
			result[i] = s
		}
		return result, nil
	case nil:
		return nil, fmt.Errorf("value must be a string list, not null")
	default:
		return nil, fmt.Errorf("value has unsupported type %T", v)
	}
}

func ToIntPtr(v any) (*int, error) {
	if v == nil {
		return nil, nil
	}
	var n int64
	switch value := v.(type) {
	case int:
		return &value, nil
	case int8:
		n = int64(value)
	case int16:
		n = int64(value)
	case int32:
		n = int64(value)
	case int64:
		n = value
	case uint:
		if uint64(value) > uint64(^uint(0)>>1) {
			return nil, fmt.Errorf("integer out of range")
		}
		res := int(value)
		return &res, nil
	case uint8:
		n = int64(value)
	case uint16:
		n = int64(value)
	case uint32:
		n = int64(value)
	case uint64:
		if value > math.MaxInt64 {
			return nil, fmt.Errorf("integer out of range")
		}
		n = int64(value)
	case float64:
		if value < float64(math.MinInt) || value >= -float64(math.MinInt) {
			return nil, fmt.Errorf("integer out of range")
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || value != math.Trunc(value) {
			return nil, fmt.Errorf("value must be an integer")
		}
		n = int64(value)
	case string:
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("value must be an integer")
		}
		n = parsed
	default:
		return nil, fmt.Errorf("value has unsupported type %T", v)
	}
	if n < math.MinInt || n > math.MaxInt {
		return nil, fmt.Errorf("integer out of range")
	}
	res := int(n)
	return &res, nil
}

func SkillPermissions(v any) (ir.Permissions, error) {
	values, ok := v.(map[string]any)
	if !ok {
		return ir.Permissions{}, fmt.Errorf("value must be an object")
	}
	result := ir.Permissions{}
	for key, raw := range values {
		if key != "allow" && key != "ask" && key != "deny" {
			if result.Extra == nil {
				result.Extra = make(map[string]any)
			}
			result.Extra[key] = raw
			continue
		}
		list, err := ToStringSlice(raw)
		if err != nil {
			return ir.Permissions{}, fmt.Errorf("%s: %w", key, err)
		}
		switch key {
		case "allow":
			result.Allow = list
		case "ask":
			result.Ask = list
		case "deny":
			result.Deny = list
		}
	}
	return result, nil
}

func ExtraFields(fm map[string]any, known map[string]bool) map[string]any {
	var extra map[string]any
	for k, v := range fm {
		if !known[k] {
			if extra == nil {
				extra = make(map[string]any)
			}
			extra[k] = v
		}
	}
	return extra
}

func DirName(p string) string {
	p = strings.TrimRight(p, "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}
