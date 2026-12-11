package parsingrule

import (
	"strconv"
	"strings"
)

var pointerUnescape = strings.NewReplacer("~1", "/", "~0", "~")

func parsePointer(path string) ([]string, bool) {
	if !strings.HasPrefix(path, "/") || len(path) > 512 {
		return nil, false
	}
	for offset := 0; offset < len(path); offset++ {
		if path[offset] != '~' {
			continue
		}
		offset++
		if offset == len(path) || (path[offset] != '0' && path[offset] != '1') {
			return nil, false
		}
	}
	parts := strings.Split(path[1:], "/")
	for index, part := range parts {
		parts[index] = pointerUnescape.Replace(part)
	}
	return parts, true
}

func valueAtPointer(fields map[string]any, path []string) (any, bool) {
	if path == nil {
		return nil, false
	}
	var value any = fields
	for _, part := range path {
		switch node := value.(type) {
		case map[string]any:
			element, ok := node[part]
			if !ok {
				return nil, false
			}
			value = element
		case []any:
			index, err := strconv.ParseUint(part, 10, 64)
			if err != nil || index >= uint64(len(node)) || len(part) > 1 && part[0] == '0' {
				return nil, false
			}
			value = node[index]
		default:
			return nil, false
		}
	}
	return value, true
}
