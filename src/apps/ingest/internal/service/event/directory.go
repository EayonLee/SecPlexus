package event

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"

	eventschema "github.com/EayonLee/SecPlexus/src/apps/ingest/schema/events"
)

// Directory 保存不可变的目录视图，避免每次查询都复制完整 OCSF 定义。
type Directory struct {
	Version         string
	Summary, Fields json.RawMessage
	Classes         map[int64]json.RawMessage
}

// LoadDirectory 从模块唯一的目录生成摘要、字段用法和事件类详情。
func LoadDirectory() (*Directory, error) {
	b, err := eventschema.Files.ReadFile("catalog.json")
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Version  string                       `json:"contract_version"`
		OCSF     string                       `json:"ocsf_version"`
		Revision string                       `json:"catalog_revision"`
		Classes  []map[string]json.RawMessage `json:"classes"`
	}
	if err = json.Unmarshal(b, &catalog); err != nil {
		return nil, err
	}
	common := map[string]any{"contract_version": catalog.Version, "ocsf_version": catalog.OCSF, "catalog_revision": catalog.Revision}
	dir := &Directory{Version: catalog.Version, Classes: make(map[int64]json.RawMessage)}
	type usage struct {
		UID   int64           `json:"class_uid"`
		Field json.RawMessage `json:"field"`
	}
	byPath := map[string][]usage{}
	for _, class := range catalog.Classes {
		var uid int64
		var fields []json.RawMessage
		if json.Unmarshal(class["class_uid"], &uid) != nil || json.Unmarshal(class["fields"], &fields) != nil {
			return nil, errors.New("invalid OCSF class definition")
		}
		detail := maps.Clone(common)
		for key, v := range class {
			detail[key] = v
		}
		if dir.Classes[uid], err = json.Marshal(detail); err != nil {
			return nil, err
		}
		delete(class, "fields")
		for _, field := range fields {
			var key struct{ Path string }
			if json.Unmarshal(field, &key) != nil || key.Path == "" {
				return nil, errors.New("missing OCSF field path")
			}
			byPath[key.Path] = append(byPath[key.Path], usage{uid, field})
		}
	}
	common["classes"] = catalog.Classes
	if dir.Summary, err = json.Marshal(common); err != nil {
		return nil, err
	}
	delete(common, "classes")
	indexed := make([]map[string]json.RawMessage, 0, len(byPath))
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		usages := byPath[path]
		var field map[string]json.RawMessage
		if err = json.Unmarshal(usages[0].Field, &field); err != nil {
			return nil, err
		}
		if field["usages"], err = json.Marshal(usages); err != nil {
			return nil, err
		}
		indexed = append(indexed, field)
	}
	common["fields"] = indexed
	dir.Fields, err = json.Marshal(common)
	return dir, err
}
