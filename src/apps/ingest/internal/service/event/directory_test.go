package event

import (
	"encoding/json"
	"testing"
)

func TestDirectoryCarriesClassScopedFields(t *testing.T) {
	dir, err := LoadDirectory()
	if err != nil {
		t.Fatal(err)
	}
	var detail struct {
		UID    int64 `json:"class_uid"`
		Fields []struct{ Path string }
	}
	if json.Unmarshal(dir.Classes[4002], &detail) != nil || detail.UID != 4002 || len(detail.Fields) == 0 {
		t.Fatal("missing HTTP activity fields")
	}
	var catalog struct {
		Fields []struct {
			Path   string
			Usages []struct {
				ClassUID int64 `json:"class_uid"`
			}
		}
	}
	if err = json.Unmarshal(dir.Fields, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, f := range catalog.Fields {
		if f.Path == detail.Fields[0].Path {
			for _, u := range f.Usages {
				if u.ClassUID == 4002 {
					return
				}
			}
		}
	}
	t.Fatal("missing scoped field usage")
}

// BenchmarkLoadDirectory 测量目录首次使用时生成全部查询视图的分配成本。
func BenchmarkLoadDirectory(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		d, err := LoadDirectory()
		if err != nil || len(d.Fields) == 0 {
			b.Fatal("could not load directory", err)
		}
	}
}
