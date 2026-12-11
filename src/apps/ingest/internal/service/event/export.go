package event

import (
	"encoding/json"
	"errors"
	"strings"
)

// Export 仅输出类目录定义的顶层字段和 OCSF 元数据。原始 JSON 数字保持精度。
func (c *Catalog) Export(raw json.RawMessage) (json.RawMessage, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	var classID int64
	if json.Unmarshal(document["class_uid"], &classID) != nil || !c.SupportsClass(classID) {
		return nil, errors.New("unknown archived event class")
	}
	allowed, meta := map[string]bool{}, map[string]bool{}
	for _, f := range c.classes[classID].Fields {
		root, rest, _ := strings.Cut(f.Path, ".")
		allowed[root] = true
		if root == "metadata" {
			name, _, _ := strings.Cut(rest, ".")
			meta[name] = true
		}
	}
	for key := range document {
		if !allowed[key] {
			delete(document, key)
		}
	}
	if m, ok := document["metadata"]; ok {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(m, &object); err != nil {
			return nil, err
		}
		for key := range object {
			if key == "spx" || !meta[key] {
				delete(object, key)
			}
		}
		var err error
		document["metadata"], err = json.Marshal(object)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(document)
}
